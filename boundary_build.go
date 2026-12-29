package schedtest

import (
	"bytes"
	"cmp"
	"context"
	"errors"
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
	files := map[string]string{}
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
		if err := literals.writeImports(pkg, meta, dir, files, sources, imports); err != nil {
			return nil, err
		}
		roots := setupRoots(pkg)
		if err := writeMachineRoots(pkg, meta, dir, files, nil, nil, roots); err != nil {
			return nil, err
		}
		for _, source := range sources {
			selected := source.selectRoots(meta, roots)
			if len(selected) == 0 {
				continue
			}
			variant := loadVariant(pkg, meta, paths, source, inputs)
			if err := writeMachineRoots(pkg, meta, dir, files, nil, variant, selected); err != nil {
				return nil, err
			}
		}
	}
	out := filepath.Join(dir, "compiled.test")
	if err := b.TestBinary(meta.Dir, out, filepath.Join(dir, "overlay.json"), boundaryTag, files); err != nil {
		return nil, err
	}
	return os.ReadFile(out)
}

// Discover the package without executing tests. Keep rejections with
// their sites so an unrelated unsupported setup cannot fail this test.
// A frame target applies to one setup in this SSA program. Ordinary
// package builds keep the inline policy while the study compares both.
func writePackageMachines(pkg *ssa.Package, meta gosource.Package, dir string, files map[string]string, frames map[*ssa.Function]*ssa.Function) error {
	return writeMachines(pkg, meta, dir, files, frames, nil)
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
			pos := site(f)
			trimmed := variantOwner{filepath.Join(meta.ImportPath, filepath.Base(pos.file)), pos.line}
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

func writeMachines(pkg *ssa.Package, meta gosource.Package, dir string, files map[string]string, frames map[*ssa.Function]*ssa.Function, variant *variantBuild) error {
	return writeMachineRoots(pkg, meta, dir, files, frames, variant, setupRoots(pkg))
}

func writeMachineFile(pkg *ssa.Package, meta gosource.Package, dir string, files map[string]string, src []byte) error {
	n := len(files)
	src, err := renameMachineSymbols(src, n, pkg.Pkg.Scope())
	if err != nil {
		return err
	}
	// A bare decimal suffix can act as a GOARCH constraint at 386.
	name := fmt.Sprintf("zz_schedtest_machine%d_test.go", n)
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, src, 0600); err != nil {
		return err
	}
	files[filepath.Join(meta.Dir, name)] = path
	return nil
}

// A registration imports schedtest. For internal tests of schedtest
// itself, emit it in the external test package and bind the host's
// private types and functions through managed frames.
func registrationPackage(pkg *ssa.Package) string {
	if internalRegistrations(pkg) {
		return pkg.Pkg.Name() + "_test"
	}
	return pkg.Pkg.Name()
}

func internalRegistrations(pkg *ssa.Package) bool {
	return pkg.Pkg.Path() == "github.com/loov/schedtest"
}

func writeMachineRoots(pkg *ssa.Package, meta gosource.Package, dir string, files map[string]string, frames map[*ssa.Function]*ssa.Function, variant *variantBuild, roots []*ssa.Function) error {
	prog := pkg.Prog
	id := ""
	if variant != nil {
		id = variant.id
		if variant.pkg != nil {
			prog = variant.pkg.Prog
		}
	}
	programScopes.Store(prog, newScopes(prog))
	defer programScopes.Delete(prog)
	slices.SortFunc(roots, func(a, b *ssa.Function) int { return cmp.Compare(a.Pos(), b.Pos()) })
	write := func(src []byte) error {
		return writeMachineFile(pkg, meta, dir, files, src)
	}
	shapes := frameShapes{}
	for _, fn := range roots {
		pos := pkg.Prog.Fset.Position(fn.Pos())
		if !pos.IsValid() {
			continue
		}
		file := filepath.Join(meta.ImportPath, filepath.Base(pos.Filename))
		var native nativeProjection
		var src []byte
		var err error
		reject := func(shared bool, err error) []byte {
			return []byte(fmt.Sprintf("\nfunc init(){st.RegisterSSARejection(%q,%q,%d,%t,%q,%t,%t)}\n", id, file, pos.Line, fn.Parent() != nil, err.Error(), shared, errors.As(err, new(Limitation))))
		}
		register, shared := "RegisterSSAMachine", "RegisterSSASharedMachine"
		if len(fn.Params) == 2 {
			register, shared = "RegisterSSACase", "RegisterSSASharedCase"
		}
		// Managed frames bind history types and the sequential specification
		// at run time. They also run initializers and pool factories.
		linear := historyArgs(fn) != nil
		managed := internalRegistrations(pkg) || linear || variant != nil && (variant.config.FreshGlobals || len(variant.config.Pools) > 0)
		if !managed && variant != nil {
			var unchanged bool
			src, unchanged, err = variant.compileFixed(fn)
			if unchanged {
				src = []byte(fmt.Sprintf("package %s\nimport st %q\nfunc init(){st.RegisterSSAAlias(%q,%q,%d,%t)}\n", registrationPackage(pkg), "github.com/loov/schedtest", id, file, pos.Line, fn.Parent() != nil))
				if err := write(src); err != nil {
					return err
				}
				continue
			}
			native.Reject = fmt.Sprintf("%s:%d: native projection does not support source variants", file, pos.Line)
		} else if !managed {
			src, err = compileFixedMachine(fn, frames[fn], &native)
		}
		// A caller can set limits after the binary has been built.
		// Generate the managed version even for specialized sites so
		// budget checks apply inside calls, loops and setup.
		memory := variant != nil && variant.config.SharedMemory
		offset, features, bindErr := shapes.add(fn, variant, memory)
		general := func(shared bool) []byte {
			return []byte(fmt.Sprintf("\nfunc init(){st.RegisterSSAFrames(%q,%q,%d,%t,%d,%d,%t,%t)}\n", id, file, pos.Line, fn.Parent() != nil, offset, len(fn.Params)-1, linear, shared))
		}
		var sharedErr error
		if bindErr == nil && variant == nil && frames[fn] == nil {
			_, _, sharedErr = shapes.add(fn, nil, true)
		}
		if frames[fn] != nil && err != nil {
			// Explicit specialization experiments report their own errors.
			bindErr = err
		}
		if bindErr != nil || managed || err != nil {
			src = []byte(fmt.Sprintf("package %s\nimport st %q\n", registrationPackage(pkg), "github.com/loov/schedtest"))
			if bindErr != nil {
				src = append(src, reject(memory, bindErr)...)
			} else {
				src = append(src, general(memory)...)
				if variant == nil {
					if sharedErr != nil {
						src = append(src, reject(true, sharedErr)...)
					} else {
						src = append(src, general(true)...)
					}
				}
			}
		} else if memory {
			src = fmt.Appendf(src, "\nfunc init(){st.%s(%q,%q,%d,%t,%d,%d,machineSSA)}\n", shared, id, file, pos.Line, fn.Parent() != nil, offset, features)
		} else {
			ordinary := src
			panicField := ""
			if native.NilPanic {
				panicField = ",NilPanic:true"
			} else if v := native.Panic; v != nil {
				// renameMachineSymbols keeps the source type in an alias even
				// if the generated declarations use the same identifier.
				typ := types.TypeString(types.Unalias(v.Type()), func(*types.Package) string { return "" })
				src = fmt.Appendf(src, "\ntype panicTypeSSA = %s\n", typ)
				panicField = ",Panic:panicTypeSSA(" + v.Value.ExactString() + ")"
			}
			src = fmt.Appendf(src, "\nfunc init(){st.%s(%q,%q,%d,%t,%d,%d,machineSSA,st.SSANativeProjection{Reject:%q,Invariant:%q,Assertion:%q%s})}\n", register, id, file, pos.Line, fn.Parent() != nil, offset, features, native.Reject, native.Invariant, native.Assertion, panicField)
			// Always analyze and emit both modes independently. When
			// the entire generated file is byte-identical, register
			// its factory twice instead of compiling another copy.
			if variant == nil && frames[fn] == nil {
				memory, err := compileSharedMachine(fn)
				if sharedErr != nil {
					src = append(src, reject(true, sharedErr)...)
				} else if err != nil {
					src = append(src, general(true)...)
				} else if bytes.Equal(ordinary, memory) {
					src = fmt.Appendf(src, "\nfunc init(){st.%s(%q,%q,%d,%t,%d,%d,machineSSA)}\n", shared, id, file, pos.Line, fn.Parent() != nil, offset, features)
				} else {
					memory = fmt.Appendf(memory, "\nfunc init(){st.%s(%q,%q,%d,%t,%d,%d,machineSSA)}\n", shared, id, file, pos.Line, fn.Parent() != nil, offset, features)
					if err := write(memory); err != nil {
						return err
					}
				}
			}
		}
		if err := write(src); err != nil {
			return err
		}
	}
	if len(shapes) > 0 {
		return write(shapes.source(registrationPackage(pkg)))
	}
	return nil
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

func compileFixedSetup(fn *ssa.Function) ([]byte, error) {
	return compileFixedMachine(fn, nil, nil)
}

func compileFixedMachine(fn, frame *ssa.Function, native *nativeProjection) (src []byte, err error) {
	defer recoverFixed(fn, &err)
	if uninstantiated(fn) || len(fn.FreeVars) != 0 {
		return nil, fmt.Errorf("%s: need a closed non-generic scenario", fn)
	}
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		return nil, err
	}
	src, err = emitFixedCalls(fn, &a, frame)
	if err == nil && native != nil {
		*native = explicitProjection(&a)
	}
	return src, err
}

// The ordinary setup has already passed the closure and signature
// checks. Analyze the configuration separately so that the generated
// variant cannot silently inherit assumptions from the default model.
func compileSharedMachine(fn *ssa.Function) (src []byte, err error) {
	defer recoverFixed(fn, &err)
	a, err := analyze(fn, ModelConfig{SharedMemory: true})
	if err != nil {
		return nil, err
	}
	return emitFixed(fn, &a)
}

// Move each machine's declarations and imports out of the way of
// the source package and of other machines in the same build.
func renameMachineSymbols(src []byte, n int, scope *types.Scope) ([]byte, error) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "", src, 0)
	if err != nil {
		return nil, err
	}
	prefix := fmt.Sprintf("schedtest%d_", n)
	// The package can already declare a name with our prefix.
	fresh := func(name string) string {
		name = prefix + name
		for scope.Lookup(name) != nil {
			name += "_"
		}
		return name
	}
	names := make(map[*ast.Object]string)
	for name, obj := range f.Scope.Objects {
		if name != "init" {
			names[obj] = fresh(name)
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
		imp.Name.Name = fresh(local)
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
