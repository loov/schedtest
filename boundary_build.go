package schedtest

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/compiler/flow"
	"github.com/loov/schedtest/internal/contract"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/typed"
	"golang.org/x/tools/go/ssa"
)

// Only nil and distinct allocations of errors.New support both equality
// and errors.Is by identity alone. The host table also records aliases
// such as os.ErrNotExist and fs.ErrNotExist across imported packages.
func (a *analysis) sameFixedError(left, right *ssa.Global) (bool, bool) {
	identity := func(g *ssa.Global) (any, bool) {
		if g == nil {
			return nil, true
		}
		v, ok := a.errorValues[g]
		if !ok {
			return nil, false
		}
		if v.presence == nilSentinel {
			return nil, true
		}
		if !v.fresh || v.typ != stringError {
			return nil, false
		}
		if host := hostSentinels[v.root.Pkg.Pkg.Path()+"."+v.root.Name()]; host != nil {
			return host, true
		}
		return v.root, true
	}
	x, ok := identity(left)
	y, known := identity(right)
	return x == y, ok && known
}

func typedConfig(fn *ssa.Function, a *analysis) (typed.Config, error) {
	cfg, err := fixedConfig(fn, a, nil)
	if err != nil {
		return typed.Config{}, err
	}
	// A built-in library model can have a direct lowering, such as
	// RWMutex.RLocker. A user replacement must never take that path.
	var replacements map[*ssa.Function]*ssa.Function
	for target, impl := range cfg.Replacements {
		if impl == libModel(target) {
			continue
		}
		if target.Pkg != fn.Pkg || impl.Pkg != fn.Pkg {
			pos := fn.Prog.Fset.Position(fn.Pos())
			return typed.Config{}, &compiler.Diagnostic{Pos: pos, Err: fmt.Errorf("%s: replacement of %s requires general frames", pos, target)}
		}
		if replacements == nil {
			replacements = map[*ssa.Function]*ssa.Function{}
		}
		replacements[target] = impl
	}
	if cfg.Locks.SyncState || len(a.typeInvariants) > 0 {
		pos := fn.Prog.Fset.Position(fn.Pos())
		return typed.Config{}, &compiler.Diagnostic{Pos: pos, Err: fmt.Errorf("%s: setup requires general frames", pos)}
	}
	return typed.Config{
		SameError: cfg.SameError, Controls: cfg.Controls, Intrinsic: cfg.Intrinsic, Globals: cfg.Globals, Locks: cfg.Locks, Invariant: cfg.Invariant,
		PanicType: cfg.PanicType, Operands: tryOrderOperands, Depth: maxCallDepth,
		SharedMemory: a.sharedMemory, AllowStruct: cfg.AllowStruct, Source: cfg.Source,
		Replacements: replacements,
	}, nil
}

func emitTypedTemplate(fn *ssa.Function, a *analysis, frame *ssa.Function) (src compiler.Source, err error) {
	defer recoverFixed(fn, &err)
	if frame != nil {
		return nil, fmt.Errorf("%s: typed snapshots choose their own stack layout", fn)
	}
	cfg, err := typedConfig(fn, a)
	if err != nil {
		return nil, err
	}
	return cfg.Machine(fn)
}

func emitFixedTemplate(fn *ssa.Function, a *analysis, frame *ssa.Function) (src compiler.Source, err error) {
	defer recoverFixed(fn, &err)
	cfg, err := fixedConfig(fn, a, frame)
	if err != nil {
		return nil, err
	}
	if compiler.TestHost != nil && frame == nil {
		return compiler.TestHost.Fixed(fn, cfg)
	}
	return compiler.Fixed(fn, cfg)
}

func fixedConfig(fn *ssa.Function, a *analysis, frame *ssa.Function) (compiler.FixedConfig, error) {
	// Match initialize, including a directive that acquires a lock.
	p := &modelExecution{compiledProgram: &compiledProgram{analysis: *a}}
	holders := a.holders || p.directivesLock()
	locks := compiler.LockObservations{TryLocks: a.tryLocks, TryWriter: a.tryWriter, Holders: holders, SyncState: a.syncState}
	// FreshGlobals records zeroed cells and relies on executing the
	// package initializer before setup. The overlay cannot omit it.
	if a.pkgInit != nil {
		pos := fn.Prog.Fset.Position(fn.Pos())
		return compiler.FixedConfig{}, &compiler.Diagnostic{Pos: pos, Err: fmt.Errorf("%s: cannot run package initialization in fixed setup", pos)}
	}
	// Use only values that analysis can recreate in the model. A
	// mutable cell without an initializer starts at its zero value.
	var globals []compiler.Global
	for _, init := range a.globals {
		if init.value != nil || init.mutable && !init.hasValue() {
			globals = append(globals, compiler.Global{Addr: init.global, Value: init.value})
		}
	}
	panicType := func(t types.Type) string { return p.writeType(t, true) }
	allow := func(n *types.Named) bool {
		sc := a.programScopes(fn.Prog)
		if sc.invariants()[n] != nil {
			return false
		}
		order, err := sc.order()
		if err != nil {
			return false
		}
		name := contract.ClassName(n)
		for class := range order.by {
			if class.typ == name {
				return false
			}
		}
		for pair := range order.before {
			if pair[0].typ == name || pair[1].typ == name {
				return false
			}
		}
		return true
	}
	// Analysis records original call sites. Redirecting f to g must
	// not pick up a separate Reject or Yield for calls to g.
	var controls []compiler.CallControl
	for _, call := range a.controls {
		controls = append(controls, compiler.CallControl{Call: call, Reject: a.reject[call.Call.StaticCallee()]})
	}
	cfg := compiler.FixedConfig{
		Invariant:    a.invariant,
		Frame:        frame,
		SharedMemory: a.sharedMemory,
		Globals:      globals,
		Locks:        locks,
		Operands:     fixedOperands,
		Source:       p.sourceAt,
		PanicType:    panicType,
		Controls:     controls,
		Intrinsic:    func(f *ssa.Function) bool { return intrinsicOf(f) != nil },
		AllowStruct:  allow,
		Replacements: a.replacements,
	}
	if len(a.errorValues) != 0 {
		cfg.SameError = a.sameFixedError
	}
	return cfg, nil
}

func fixedOperands(fn *ssa.Function) (map[*ssa.BasicBlock][]ssa.Instruction, []ssa.Instruction) {
	order, err := tryOrderOperands(fn)
	if err != nil {
		panic(err)
	}
	return order.FixedBlocks(fn, false)
}

const boundaryTag = "schedtest_ssa"

// Build once per package process. Keep a copy independent of the
// first test's TempDir so its cleanup cannot race another test.
func buildChild(b gosource.Build, dir string, sources sourceVariants) ([]byte, error) {
	meta, err := b.List(startDir)
	if err != nil {
		return nil, err
	}
	link, err := newTestLinker(meta, dir, make(map[string]string))
	if err != nil {
		return nil, err
	}
	var last *packageCompiler
	var internal setupIndex
	// A package with external tests alone can still declare a setup
	// in its ordinary files.
	imports := map[string]bool{}
	local := meta.TestGoFiles
	if len(local) == 0 {
		local = meta.GoFiles
	}
	for _, tests := range [][]string{local, meta.XTestGoFiles} {
		if len(tests) == 0 {
			continue
		}
		paths, err := meta.TestFiles(tests[0])
		if err != nil {
			return nil, err
		}
		inputs := sources.overlayInputs()
		literals := literalImports{}
		pkg, err := loadOverlayFiles(meta, paths, nil, inputs, literals)
		if err != nil {
			return nil, err
		}
		c := link.compiler(pkg)
		last = c
		if internal != nil {
			c.index = internal
		}
		if err := literals.writeImports(c, sources, imports); err != nil {
			return nil, err
		}
		if err := c.compilePackage(pkg, meta, paths, sources, inputs); err != nil {
			return nil, err
		}
		// Our own internal tests cannot import schedtest. Their managed
		// setups belong in the external lookup, whose package determines
		// which names are free. Without external sources the generated
		// file has a package to itself.
		if testingSchedtest(pkg) && len(meta.XTestGoFiles) > 0 {
			internal = c.index
			continue
		}
		if err := c.finish(); err != nil {
			return nil, err
		}
	}
	if last != nil {
		if err := last.finishBlocks(); err != nil {
			return nil, err
		}
	}
	if compiler.TestHost != nil {
		tests, err := compiler.TestHost.Files()
		if err != nil {
			return nil, err
		}
		for _, src := range tests {
			if err := link.write(last.prefix+"_", src); err != nil {
				return nil, err
			}
		}
	}
	out := filepath.Join(dir, "compiled.test")
	if err := b.TestBinary(meta.Dir, out, filepath.Join(dir, "overlay.json"), boundaryTag, link.files); err != nil {
		return nil, err
	}
	return os.ReadFile(out) //nolint:forbidigo // Child build artifact outside the source overlay.
}

// A test binary has one compiled block for each distinct sequence of operations.
// The setup can live in either test package or one of its imports.
type testLinker struct {
	meta   gosource.Package
	dir    string
	files  map[string]string
	blocks frameShapes
	added  []*ast.File
}

func newTestLinker(meta gosource.Package, dir string, files map[string]string) (*testLinker, error) {
	added, err := meta.AddedTestFiles(boundaryTag)
	if err != nil {
		return nil, err
	}
	return &testLinker{meta: meta, dir: dir, files: files, blocks: make(frameShapes), added: added}, nil
}

func (sources sourceVariants) overlayInputs() overlayInputs {
	for _, source := range sources {
		if len(source.config.Overlay) > 0 {
			return make(overlayInputs)
		}
	}
	return nil
}

func setupSignature(sig *types.Signature) bool {
	n := sig.Params().Len()
	if sig.Recv() != nil {
		n++
	}
	return (n <= 2 || n == 3 && historySignature(sig) != nil) &&
		sig.Results().Len() == 0 && !sig.Variadic()
}

func setupRoots(pkg *ssa.Package) []*ssa.Function {
	var roots []*ssa.Function
	visitScenarios(pkg, func(fn *ssa.Function) {
		if setupSignature(fn.Signature) {
			roots = append(roots, fn)
		}
	})
	slices.SortFunc(roots, func(a, b *ssa.Function) int { return cmp.Compare(a.Pos(), b.Pos()) })
	return roots
}

// A package audit can have hundreds of source edits for unrelated
// tests. Compile each edit only for the declarations that requested it.
// Include every setup on a selected line to preserve ambiguity errors.
func (v sourceVariant) selectRoots(meta gosource.Package, roots []*ssa.Function) []*ssa.Function {
	if len(v.owners) == 0 {
		return roots
	}
	site := func(fn *ssa.Function) variantOwner {
		pos := fn.Prog.Fset.Position(fn.Pos())
		return variantOwner{pos.Filename, pos.Line}
	}
	// A trimmed host can reuse an imported object built in a different
	// checkout. Its absolute //line path may be stale. Keep possible
	// declarations on that line for the child to resolve with local paths.
	var absoluteLines map[int]bool
	if gosource.TrimmedPaths() {
		absoluteLines = map[int]bool{}
		for _, owner := range v.owners {
			if filepath.IsAbs(owner.file) {
				absoluteLines[owner.line] = true
			}
		}
	}
	selected := map[variantOwner]bool{}
	for _, root := range roots {
		for f := root; f != nil; f = f.Parent() {
			addr := setupPosition(meta.ImportPath, f)
			pos, trimmed := variantOwner{addr.reported.absolute, addr.line}, variantOwner{addr.reported.path, addr.line}
			if slices.Contains(v.owners, pos) || slices.Contains(v.owners, trimmed) ||
				absoluteLines[addr.line] && filepath.IsAbs(trimmed.file) {
				selected[site(root)] = true
				break
			}
		}
	}
	var out []*ssa.Function
	for _, root := range roots {
		if selected[site(root)] {
			out = append(out, root)
		}
	}
	return out
}

func (l *testLinker) write(prefix string, src compiler.Source) error {
	n := len(l.files)
	// A bare decimal suffix can act as a GOARCH constraint at 386.
	name := fmt.Sprintf("zz_schedtest_machine%d_test.go", n)
	return l.addFile(l.meta.Dir, name, src.Bind(prefix))
}

func (l *testLinker) addFile(dir, name string, data []byte) error {
	path := filepath.Join(l.dir, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		return err
	}
	l.files[filepath.Join(dir, name)] = path
	return nil
}

// The overlay imports schedtest. For internal tests of schedtest
// itself, emit it in the external test package and bind the host's
// private types and functions through managed frames.
func overlayPackage(pkg *ssa.Package) string {
	if testingSchedtest(pkg) {
		return pkg.Pkg.Name() + "_test"
	}
	return pkg.Pkg.Name()
}

func testingSchedtest(pkg *ssa.Package) bool {
	return pkg.Pkg.Path() == "github.com/loov/schedtest"
}

// The coverage survey calls emitFixed directly after analysis. Report
// model limitations during either phase as source diagnostics.
func recoverFixed(fn *ssa.Function, err *error) {
	if v := recover(); v != nil {
		switch l := v.(type) {
		case limitation:
			*err = fmt.Errorf("%s: %w", fn, Limitation(l))
		case *flow.Refusal:
			*err = &compiler.Diagnostic{Pos: l.Pos, Err: fmt.Errorf("%s: %w", fn, Limitation(l.Error()))}
		default:
			panic(v)
		}
	}
}

// Go forbids a package declaration from colliding with an import in
// any file. Reserve a prefix against the package and all file scopes
// once, then give each distinct machine its own number under it.
type machineNames struct {
	prefix string
	shadow bool // a package declaration hides a predeclared identifier
}

func (n *machineNames) avoid(name string) {
	for strings.HasPrefix(name, n.prefix) {
		n.prefix += "_"
	}
}

func (l *testLinker) names(pkg *ssa.Package) machineNames {
	n := machineNames{prefix: "schedtest"}
	declare := func(name string) {
		n.shadow = n.shadow || types.Universe.Lookup(name) != nil
	}
	scope := pkg.Pkg.Scope()
	for _, name := range scope.Names() {
		n.avoid(name)
		declare(name)
	}
	for i := range scope.NumChildren() {
		for _, name := range scope.Child(i).Names() {
			n.avoid(name)
		}
	}
	for _, file := range l.added {
		if file.Name.Name != overlayPackage(pkg) {
			continue
		}
		// Include uses so that implicit import names are covered without
		// loading the child's dependencies. Only top-level declarations
		// can shadow builtins in another file.
		ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
			switch x := node.(type) {
			case *ast.Ident:
				n.avoid(x.Name)
			case *ast.FuncDecl:
				if x.Recv == nil {
					declare(x.Name.Name)
				}
			case *ast.TypeSpec:
				if len(stack) == 2 {
					declare(x.Name.Name)
				}
			case *ast.ValueSpec:
				if len(stack) == 2 {
					for _, id := range x.Names {
						declare(id.Name)
					}
				}
			}
			return true
		})
	}
	return n
}
