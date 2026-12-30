package typed

import (
	"fmt"
	"go/types"
	"path/filepath"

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
		if named.Obj().Pkg() != c.pkg.Pkg || c.allow == nil || !c.allow(named) {
			return at(p.Parent(), p.Pos(), "need a local case without type contracts")
		}
	}
	layout := t.Underlying()
	if !inputLayout(layout) {
		return at(p.Parent(), p.Pos(), "need a scalar or plain record case")
	}
	c.inputType = layout.String()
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
		return t.Len() <= 4096 && scalar(t.Elem()) && inputLayout(t.Elem())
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
	switch t := v.typ.Underlying().(type) {
	case *types.Array:
		for i, child := range v.members {
			child.setInput(fmt.Sprintf("%s[%d]", expr, i))
		}
	case *types.Struct:
		for i, child := range v.members {
			child.setInput(expr + "." + t.Field(i).Name())
		}
	default:
		v.input, v.initial = expr, nil
	}
}
