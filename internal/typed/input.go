package typed

import (
	"fmt"
	"go/types"
	"path/filepath"

	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

// The factory takes a case by its underlying type. This works for
// function-local declarations too. Keep field names and tags intact so
// the boundary can check assignability before converting the argument.
func (c *compiler) bindInput(p *ssa.Parameter, invariant *ssa.Function) error {
	t := types.Unalias(p.Type())
	ptr, indirect := t.(*types.Pointer)
	if indirect {
		t = types.Unalias(ptr.Elem())
	}
	if named, ok := t.(*types.Named); ok {
		if _, array := named.Underlying().(*types.Array); array {
			return at(p.Parent(), p.Pos(), "need an unnamed array case")
		}
		if named.Obj().Pkg() != c.pkg.Pkg || !c.allowRecord(named) {
			return at(p.Parent(), p.Pos(), "need a local case without type contracts")
		}
	}
	layout := t.Underlying()
	c.inputType = layout.String()
	if !inputLayout(layout) {
		// Library types can appear in a package-level case without
		// importing or reconstructing their implementation fields.
		named, ok := t.(*types.Named)
		if !ok || !indirect || !c.linked || named.TypeArgs().Len() != 0 || named.Obj().Parent() != c.pkg.Pkg.Scope() || !c.checkInput(layout, "(*input)", p) {
			return at(p.Parent(), p.Pos(), "need a scalar or plain record case")
		}
		c.inputType = named.Obj().Name()
	}
	if !indirect {
		c.cells[p] = &cell{typ: t, input: "input"}
		return nil
	}
	c.inputType = "*" + c.inputType
	v, err := c.allocate(p, t, p.Name())
	if err != nil {
		return err
	}
	v.setInput("(*input)")
	c.cells[p] = v
	if invariant == nil && types.NewMethodSet(p.Type()).Lookup(nil, "Invariant") != nil {
		return at(p.Parent(), p.Pos(), "missing case invariant analysis")
	}
	if invariant != nil {
		if len(invariant.Params) != 1 || !types.Identical(invariant.Params[0].Type(), p.Type()) {
			return at(p.Parent(), p.Pos(), "need a direct case invariant")
		}
		c.cells[invariant.Params[0]] = v
		pos := invariant.Prog.Fset.Position(invariant.Pos())
		c.checks = append(c.checks, check{closure: closure{fn: invariant}, site: fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)})
	}
	return nil
}

func inputLayout(t types.Type) bool {
	switch t := t.(type) {
	case *types.Basic:
		return scalar(t)
	case *types.Array:
		return arrayElements(t, 4096) > 0
	case *types.Struct:
		for f := range t.Fields() {
			if f.Embedded() || f.Name() == "_" || !inputLayout(f.Type()) {
				return false
			}
		}
		return true
	}
	return false
}

// Only leaves survive in the snapshot. Once copied, pointer aliases
// address these cells and no longer depend on the caller's storage.
func (v *cell) setInput(expr string) {
	if fixed.ZeroCaseField(v.typ) {
		return
	}
	switch t := v.typ.Underlying().(type) {
	case *types.Array:
		for i := range v.members {
			v.member(i).setInput(fmt.Sprintf("%s[%d]", expr, i))
		}
	case *types.Struct:
		for i, child := range v.members {
			child.setInput(expr + "." + t.Field(i).Name())
		}
	default:
		v.input, v.initial = expr, nil
	}
}

// Validate the original storage by address. Copying a used mutex or
// atomic into an interface just to inspect it would itself be invalid.
func (c *compiler) checkInput(t types.Type, expr string, p *ssa.Parameter) bool {
	if fixed.ZeroCaseField(t) {
		pos := p.Parent().Prog.Fset.Position(p.Parent().Pos())
		site := fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
		c.zeroInput = true
		c.initCode = append(c.initCode, fixed.Fragment(`if !@reflect.ValueOf(&%s).Elem().IsZero(){return 0,@fmt.Errorf("%%s: case input %%s must be the zero value",%q,%q)}`, expr, site, types.Unalias(t).String()))
		return true
	}
	if n, ok := types.Unalias(t).(*types.Named); ok {
		if _, record := n.Underlying().(*types.Struct); !record || n.Obj().Pkg() != c.pkg.Pkg || !c.allowRecord(n) {
			return false
		}
		t = n.Underlying()
	}
	if rec, ok := t.(*types.Struct); ok {
		for f := range rec.Fields() {
			if f.Embedded() || f.Name() == "_" || !c.checkInput(f.Type(), expr+"."+f.Name(), p) {
				return false
			}
		}
		return true
	}
	return inputLayout(t)
}
