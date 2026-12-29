package schedtest

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"reflect"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// Keep each parsed file with the exact bytes its positions address.
// The synthetic SSA initializer has no syntax of its own.
type overlayInputs map[*token.File]overlayInput

type overlayInput struct {
	source []byte
	file   *ast.File
}

// Only a package variable can identify an initializer across loads.
// Require a name in its declaration that resolves to a package object.
func (inputs overlayInputs) variable(pkg *ssa.Package, pos token.Pos) *ast.ValueSpec {
	file := inputs[pkg.Prog.Fset.File(pos)].file
	if file == nil {
		return nil
	}
	for _, decl := range file.Decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok || d.Tok != token.VAR || pos < d.Pos() || pos >= d.End() {
			continue
		}
		for _, spec := range d.Specs {
			if spec.Pos() <= pos && pos < spec.End() {
				return spec.(*ast.ValueSpec)
			}
		}
	}
	return nil
}

// Each overlay owns its SSA program. Keep the host program
// for runtime registration positions and the generated file namespace.
type variantBuild struct {
	sourceVariant
	pkg    *ssa.Package
	err    error
	sites  map[token.Position]*ssa.Function
	inputs overlayInputs
	lines  map[string][]string
}

func loadVariant(host *ssa.Package, meta gosource.Package, paths []string, source sourceVariant, inputs overlayInputs) *variantBuild {
	// Directives and replacements change the analysis, not the Go files.
	// Emission is sequential and machine restores each rewritten call
	// before the next setup. Only an overlay needs a new package.
	v := &variantBuild{sourceVariant: source, pkg: host}
	if len(source.config.Overlay) > 0 {
		v.inputs = maps.Clone(inputs)
		v.pkg, v.err = loadOverlayFiles(meta, paths, source.config.Overlay, v.inputs, nil)
		if v.err != nil {
			return v
		}
		v.lines = overlayLines(meta.Dir, source.config.Overlay)
	}
	v.sites = make(map[token.Position]*ssa.Function)
	visitScenarios(v.pkg, func(fn *ssa.Function) {
		pos := fn.Prog.Fset.PositionFor(fn.Pos(), false)
		if _, dup := v.sites[pos]; dup {
			fn = nil
		}
		v.sites[pos] = fn
	})
	return v
}

// Match the enclosing declaration by its package object. A literal in
// a package initializer belongs to the variable spec that evaluates it.
func (v *variantBuild) declarations(host, outer *ssa.Function) (ast.Node, ast.Node, *ssa.Function) {
	if outer == host.Pkg.Func("init") {
		spec := v.inputs.variable(host.Pkg, host.Pos())
		if spec != nil {
			for _, name := range spec.Names {
				obj := host.Pkg.Var(name.Name)
				if obj == nil || obj.Pos() != name.Pos() {
					continue
				}
				other := v.pkg.Var(obj.Name())
				if other == nil {
					break
				}
				if edited := v.inputs.variable(v.pkg, other.Pos()); edited != nil {
					return spec, edited, v.pkg.Func("init")
				}
			}
		}
		return nil, nil, nil
	}
	var after *ssa.Function
	if outer.Signature.Recv() != nil {
		if method := matchingMethod(outer, v.pkg); method != nil {
			after = v.pkg.Prog.FuncValue(method)
		}
	} else if obj := outer.Object(); obj != nil && obj.Parent() == host.Pkg.Pkg.Scope() {
		after = v.pkg.Func(obj.Name())
	}
	if after == nil {
		return nil, nil, nil
	}
	return outer.Syntax(), after.Syntax(), after
}

// A literal can move with its enclosing declaration. Preserve the
// physical offset within its exact source span. Only the body of this
// setup can differ within the declaration.
func (v *variantBuild) literal(host *ssa.Function) *ssa.Function {
	original, ok := host.Syntax().(*ast.FuncLit)
	if !ok {
		return nil
	}
	// The caller can supply an unchanged file, for example as a
	// control before a mutation. A method literal needs no owner
	// lookup when both parsed files are identical.
	pos := host.Prog.Fset.PositionFor(host.Pos(), false)
	if fn := v.sites[pos]; fn != nil {
		before, one := v.inputs[host.Prog.Fset.File(host.Pos())]
		after, two := v.inputs[fn.Prog.Fset.File(fn.Pos())]
		if one && two && bytes.Equal(before.source, after.source) {
			return fn
		}
	}
	outer := func(fn *ssa.Function) *ssa.Function {
		for fn.Parent() != nil {
			fn = fn.Parent()
		}
		return fn
	}
	beforeDecl, afterDecl, after := v.declarations(host, outer(host))
	if beforeDecl == nil || afterDecl == nil {
		return nil
	}
	span := func(prog *ssa.Program, decl ast.Node) (*token.File, int, []byte) {
		file := prog.Fset.File(decl.Pos())
		data, ok := v.inputs[file]
		if !ok {
			return nil, 0, nil
		}
		start := file.Offset(decl.Pos())
		return file, start, data.source[start:file.Offset(decl.End())]
	}
	old, start, a := span(host.Prog, beforeDecl)
	file, base, b := span(v.pkg.Prog, afterDecl)
	if old == nil || file == nil || old.Name() != file.Name() {
		return nil
	}
	delta := old.Offset(host.Pos()) - start
	if delta < 0 || delta >= len(a) || delta >= len(b) {
		return nil
	}
	fn := v.sites[file.PositionFor(file.Pos(base+delta), false)]
	if fn == nil || outer(fn) != after {
		return nil
	}
	// A mutation can change the actor code within this literal.
	// Require the entire surrounding declaration to match on both
	// sides, including the binding expression and the signature.
	body, ok := fn.Syntax().(*ast.FuncLit)
	if !ok {
		return nil
	}
	if !bytes.Equal(a[:old.Offset(original.Body.Lbrace)-start], b[:file.Offset(body.Body.Lbrace)-base]) ||
		!bytes.Equal(a[old.Offset(original.Body.Rbrace)-start:], b[file.Offset(body.Body.Rbrace)-base:]) {
		return nil
	}
	return fn
}

// Resolve declarations against the host file. A line in a changed file
// can hold a completely different literal, even with the same signature.
func (v *variantBuild) resolve(host *ssa.Function) (*ssa.Function, error) {
	pos := host.Prog.Fset.PositionFor(host.Pos(), false)
	if v.err != nil {
		return nil, fmt.Errorf("%s: %w", pos, v.err)
	}
	fn := v.sites[pos]
	if _, edited := v.lines[filepath.Clean(pos.Filename)]; edited {
		obj := host.Object()
		if obj == nil || obj.Parent() != host.Pkg.Pkg.Scope() {
			fn = v.literal(host)
			if fn == nil {
				return nil, fmt.Errorf("%s: cannot locate scenario, use a named setup when editing its enclosing declaration", pos)
			}
		} else {
			fn = v.pkg.Func(obj.Name())
		}
		if fn != nil && fn.Prog.Fset.PositionFor(fn.Pos(), false).Filename != pos.Filename {
			fn = nil
		}
	}
	if fn == nil || len(fn.Params) != len(host.Params) || !scenarioPointer(fn.Params[0].Type()) || fn.Signature.Results().Len() != 0 || fn.Signature.Variadic() || uninstantiated(fn) {
		return nil, fmt.Errorf("%s: cannot locate scenario with the original signature in source variant", pos)
	}
	if len(v.config.Overlay) > 0 {
		input := 1
		if historyArgs(host) != nil {
			input++
		}
		if len(host.Params) > input && !sameCaseInput(host.Params[input].Type(), fn.Params[input].Type(), fn.Prog) {
			return nil, fmt.Errorf("%s: incompatible overlay case input", pos)
		}
	}
	return fn, nil
}

// An overlay loads a fresh set of type objects. Resolve each named
// declaration in the edited program and compare its layout, including
// type arguments that do not occur in the fields.
func sameCaseInput(host, edited types.Type, prog *ssa.Program) bool {
	seen := map[[2]*types.Named]bool{}
	var same func(types.Type, types.Type) bool
	same = func(a, b types.Type) bool {
		a, b = types.Unalias(a), types.Unalias(b)
		if types.Identical(a, b) {
			return true
		}
		switch x := a.(type) {
		case *types.Pointer:
			y, ok := b.(*types.Pointer)
			return ok && same(x.Elem(), y.Elem())
		case *types.Array:
			y, ok := b.(*types.Array)
			return ok && x.Len() == y.Len() && same(x.Elem(), y.Elem())
		case *types.Named:
			y, ok := b.(*types.Named)
			if !ok || x.TypeArgs().Len() != y.TypeArgs().Len() {
				return false
			}
			obj := x.Origin().Obj()
			if obj.Pkg() == nil || obj.Parent() != obj.Pkg().Scope() {
				return false
			}
			pkg := prog.ImportedPackage(obj.Pkg().Path())
			if pkg == nil || pkg.Pkg.Scope().Lookup(obj.Name()) != y.Origin().Obj() {
				return false
			}
			pair := [2]*types.Named{x, y}
			if seen[pair] {
				return true
			}
			seen[pair] = true
			for i := range x.TypeArgs().Len() {
				if !same(x.TypeArgs().At(i), y.TypeArgs().At(i)) {
					return false
				}
			}
			return same(x.Underlying(), y.Underlying())
		case *types.Struct:
			y, ok := b.(*types.Struct)
			if !ok || x.NumFields() != y.NumFields() {
				return false
			}
			// Substitute only the field types we have proved equivalent.
			// Let Go check the field identities, embedding and tags.
			fields := make([]*types.Var, x.NumFields())
			tags := make([]string, len(fields))
			for i := range fields {
				f := x.Field(i)
				t := y.Field(i).Type()
				if !same(f.Type(), t) {
					return false
				}
				fields[i] = types.NewField(f.Pos(), f.Pkg(), f.Name(), t, f.Embedded())
				tags[i] = x.Tag(i)
			}
			return types.Identical(types.NewStruct(fields, tags), y)
		}
		return false
	}
	return same(host, edited)
}

func (v *variantBuild) compileFixed(host *ssa.Function) (src []byte, unchanged bool, err error) {
	defer recoverFixed(host, &err)
	fn, err := v.resolve(host)
	if err != nil {
		return nil, false, err
	}
	// A managed setup can reconstruct a captured testing handle.
	// The fixed constructor has no capture arguments.
	if len(fn.FreeVars) != 0 {
		return nil, false, fmt.Errorf("%s: need a closed scenario", fn)
	}
	a, err := analyze(fn, v.config)
	if err != nil {
		return nil, false, err
	}
	// Sentinels may list package errors that only some setups use.
	// Reuse the ordinary registration only after proving the whole
	// remaining configuration is empty. Other variants can change
	// code or instrumentation even without a new error identity.
	if !a.usesSentinel && len(v.config.Sentinels) != 0 {
		rest := v.config
		rest.Sentinels = nil
		if reflect.ValueOf(rest).IsZero() {
			return nil, true, nil
		}
	}
	if len(v.config.Replace) > 0 {
		calls, err := variantCalls(fn, &a, v.config.Replace)
		if err != nil {
			return nil, false, err
		}
		// The next setup is analyzed independently. Restore even when
		// emission rejects an operation or panics. All rewritten operands
		// are package functions, which have no local SSA use lists.
		defer func() {
			for call, target := range calls {
				call.Call.Value = target
			}
		}()
		for call, target := range calls {
			call.Call.Value = a.replacements[target]
		}
	}
	// Replay sites embed source text at emission time. Share the
	// selected lines across all the setups in this variant.
	a.overlay = v.lines
	src, err = emitFixed(fn, &a)
	return src, false, err
}

// Analysis has already checked each replacement's identity and signature.
// Rewrite direct calls here. The emitter applies interface replacements
// when it resolves a concrete receiver. A function value or a deferred
// call needs its own lowering before it can share this path.
func variantCalls(root *ssa.Function, a *analysis, replace map[string]string) (map[*ssa.Call]*ssa.Function, error) {
	targets := map[*ssa.Function]bool{}
	for target, impl := range a.replacements {
		if target.Pkg == nil {
			continue
		}
		key, _ := boundary(root.Pkg.Pkg, target)
		if _, ok := replace[key]; !ok {
			continue
		}
		obj, recv := target.Object(), target.Signature.Recv()
		if impl != root.Pkg.Func(replace[key]) || obj == nil || target.Synthetic != "" || recv == nil && obj.Parent() != target.Pkg.Pkg.Scope() {
			return nil, fmt.Errorf("%s: replacement needs a declared function or method", root.Prog.Fset.Position(root.Pos()))
		}
		targets[target] = false
		if recv != nil {
			for _, table := range a.tables {
				if types.Identical(table.typ, recv.Type()) && table.methods[obj.Id()] == impl {
					targets[target] = true
					break
				}
			}
		}
	}
	calls := map[*ssa.Call]*ssa.Function{}
	for _, fn := range a.functions {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				if _, debug := ins.(*ssa.DebugRef); debug {
					continue
				}
				for _, arg := range ins.Operands(nil) {
					if arg == nil {
						continue
					}
					target, _ := (*arg).(*ssa.Function)
					if g, ok := (*arg).(*ssa.Global); ok {
						target = a.globalFuncs[g]
					}
					if _, ok := targets[target]; !ok {
						continue
					}
					call, direct := ins.(*ssa.Call)
					if !direct || arg != &call.Call.Value || call.Call.Value != target {
						return nil, fmt.Errorf("%s: replacement needs a direct call", position(ins))
					}
					targets[target] = true
					calls[call] = target
				}
			}
		}
	}
	if len(targets) != len(replace) {
		return nil, fmt.Errorf("%s: unresolved replacement", root.Prog.Fset.Position(root.Pos()))
	}
	for _, used := range targets {
		if !used {
			return nil, fmt.Errorf("%s: replacement needs a direct call", root.Prog.Fset.Position(root.Pos()))
		}
	}
	return calls, nil
}
