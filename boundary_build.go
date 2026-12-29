package schedtest

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"

	"github.com/loov/schedtest/internal/contract"
	"github.com/loov/schedtest/internal/gosource"
	"github.com/loov/schedtest/internal/ssac"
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

// Fixed layouts cannot yet run implicit checks on a setup object.
// Use the model's own index, including directives on nested fields.
func emitFixed(fn *ssa.Function, a *analysis) (src []byte, err error) {
	return emitFixedCalls(fn, a, nil)
}

func emitFixedCalls(fn *ssa.Function, a *analysis, frame *ssa.Function) (src []byte, err error) {
	defer recoverFixed(fn, &err)
	// Match initialize, including a directive that acquires a lock.
	p := &program{analysis: *a}
	holders := a.holders || p.directivesLock()
	locks := ssac.LockObservations{TryLocks: a.tryLocks, TryWriter: a.tryWriter, Holders: holders, SyncState: a.syncState}
	// FreshGlobals records zeroed cells and relies on executing the
	// package initializer before setup. The overlay cannot omit it.
	if a.pkgInit != nil {
		return nil, fmt.Errorf("%s: cannot run package initialization in fixed setup", fn.Prog.Fset.Position(fn.Pos()))
	}
	// Use only values that analysis can recreate in the model. A
	// mutable cell without an initializer starts at its zero value.
	var globals []ssac.Global
	for _, init := range a.globals {
		if init.value != nil || init.mutable && !init.hasValue() {
			globals = append(globals, ssac.Global{Addr: init.global, Value: init.value})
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
	var controls []ssac.CallControl
	for _, call := range a.controls {
		controls = append(controls, ssac.CallControl{Call: call, Reject: a.reject[call.Call.StaticCallee()]})
	}
	bindings := ssac.Bindings{
		Controls:     controls,
		Intrinsic:    func(f *ssa.Function) bool { return intrinsicOf(f) != nil },
		AllowStruct:  allow,
		Replacements: a.replacements,
	}
	if len(a.errorValues) != 0 {
		bindings.SameError = a.sameFixedError
	}
	return ssac.Fixed(fn, a.invariant, frame, a.sharedMemory, globals, locks, fixedOperands, p.sourceAt, panicType, bindings)
}

// The fixed emitter can omit an early copy only when it proves the
// checked value cannot change. Keep the original SSA instruction as
// the key for that proof, including inside an expanded helper.
func fixedOperands(fn *ssa.Function) (map[*ssa.BasicBlock][]ssa.Instruction, []ssa.Instruction) {
	order := orderOperands(fn)
	if order == nil {
		return nil, nil
	}
	blocks := make(map[*ssa.BasicBlock][]ssa.Instruction, len(fn.Blocks))
	var checks []ssa.Instruction
	for _, block := range fn.Blocks {
		var code []ssa.Instruction
		order.emitBlock(block, nil, func(ins ssa.Instruction) {
			if check, ok := ins.(*operandCheck); ok {
				checks = append(checks, check.Instruction)
			} else if order.copies[ins] == nil {
				code = append(code, ins)
			}
		})
		blocks[block] = code
	}
	return blocks, checks
}

const boundaryTag = "schedtest_ssa"

// Build once per package process. Keep a copy independent of the
// first test's TempDir so its cleanup cannot race another test.
func buildChild(ctx context.Context, dir string, sources sourceVariants) ([]byte, error) {
	b := gosource.Build{Context: ctx}
	meta, err := b.List(startDir)
	if err != nil {
		return nil, err
	}
	link := newTestLinker(meta, dir, make(map[string]string))
	var host *ssa.Package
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
		host = pkg
		c := link.compiler(pkg)
		if err := literals.writeImports(c, sources, imports); err != nil {
			return nil, err
		}
		if err := c.compilePackage(pkg, meta, paths, sources, inputs); err != nil {
			return nil, err
		}
		if err := c.finish(); err != nil {
			return nil, err
		}
	}
	if err := link.finish(host); err != nil {
		return nil, err
	}
	out := filepath.Join(dir, "compiled.test")
	if err := b.TestBinary(meta.Dir, out, filepath.Join(dir, "overlay.json"), boundaryTag, link.files); err != nil {
		return nil, err
	}
	return os.ReadFile(out)
}

// A test binary has one compiled block for each distinct sequence of operations.
// The setup can live in either test package or one of its imports.
type testLinker struct {
	meta   gosource.Package
	dir    string
	files  map[string]string
	blocks frameShapes
}

func newTestLinker(meta gosource.Package, dir string, files map[string]string) *testLinker {
	return &testLinker{meta: meta, dir: dir, files: files, blocks: make(frameShapes)}
}

func (l *testLinker) finish(host *ssa.Package) error {
	if len(l.blocks) == 0 {
		return nil
	}
	return l.write(host, l.blocks.source(overlayPackage(host)))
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
	selected := map[variantOwner]bool{}
	for _, root := range roots {
		for f := root; f != nil; f = f.Parent() {
			addr := setupPosition(meta.ImportPath, f)
			pos, trimmed := variantOwner{addr.reported.absolute, addr.line}, variantOwner{addr.reported.path, addr.line}
			if slices.Contains(v.owners, pos) || slices.Contains(v.owners, trimmed) {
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

func (l *testLinker) write(pkg *ssa.Package, src []byte) error {
	n := len(l.files)
	src, err := renameMachineSymbols(src, n, pkg.Pkg.Scope())
	if err != nil {
		return err
	}
	// A bare decimal suffix can act as a GOARCH constraint at 386.
	name := fmt.Sprintf("zz_schedtest_machine%d_test.go", n)
	path := filepath.Join(l.dir, name)
	if err := os.WriteFile(path, src, 0600); err != nil {
		return err
	}
	l.files[filepath.Join(l.meta.Dir, name)] = path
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
		if l, ok := v.(limitation); ok {
			*err = fmt.Errorf("%s: %w", fn, Limitation(l))
			return
		}
		panic(v)
	}
}

func machineName(n int, scope *types.Scope, name string) string {
	name = fmt.Sprintf("schedtest%d_%s", n, name)
	for scope.Lookup(name) != nil {
		name += "_"
	}
	return name
}

// Move each machine's declarations and imports out of the way of
// the source package and of other machines in the same build.
func renameMachineSymbols(src []byte, n int, scope *types.Scope) ([]byte, error) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "", src, 0)
	if err != nil {
		return nil, err
	}
	names := make(map[*ast.Object]string)
	for name, obj := range f.Scope.Objects {
		if name != "init" {
			names[obj] = machineName(n, scope, name)
		}
	}
	// The parser binds declarations but leaves imports unresolved.
	// All imports in a generated file have explicit names.
	imports := make(map[string]string)
	for _, imp := range f.Imports {
		if imp.Name == nil {
			return nil, fmt.Errorf("schedtest: missing generated import name for %s", imp.Path.Value)
		}
		local := imp.Name.Name
		imp.Name.Name = machineName(n, scope, local)
		imports[local] = imp.Name.Name
	}
	ast.Inspect(f, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.TypeSpec:
			// Top-level aliases in the emitter refer to source or
			// predeclared types. Parsing this file alone can bind
			// their operands to unrelated generated declarations.
			if name, ok := names[x.Name.Obj]; ok && x.Assign.IsValid() {
				x.Name.Name = name
				return false
			}
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && id.Obj == nil {
				if name, ok := imports[id.Name]; ok {
					id.Name = name
				}
			}
		case *ast.Ident:
			if name, ok := names[x.Obj]; ok {
				x.Name = name
			}
		}
		return true
	})
	var out bytes.Buffer
	err = format.Node(&out, fs, f)
	return out.Bytes(), err
}
