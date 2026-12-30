package typed

import (
	"fmt"
	"go/types"
	"path/filepath"

	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

func (s *initializer) bindInput(p *ssa.Parameter, invariant *ssa.Function) error {
	c := s.compiler
	layout, err := codegen.CaseLayout(p, c.allow, &s.budget)
	if err != nil {
		return at(p.Parent(), p.Pos(), err.Error())
	}
	t := types.Unalias(p.Type())
	ptr, indirect := t.(*types.Pointer)
	c.inputType = types.TypeString(layout, func(*types.Package) string { return "" })
	if !indirect {
		c.cells[p] = &cell{typ: t, input: "input"}
		return nil
	}
	c.inputType = "*" + c.inputType
	v, err := c.allocate(p, types.Unalias(ptr.Elem()), p.Name())
	if err != nil {
		return err
	}
	v.setInput("(*input)", func(t types.Type, expr string) {
		// Check the original storage by address. Copying a used mutex
		// or atomic into an interface to inspect it is itself invalid.
		pos := p.Parent().Prog.Fset.Position(p.Parent().Pos())
		site := fmt.Sprintf("%s:%d", filepath.Base(pos.Filename), pos.Line)
		c.zeroInput = true
		c.initCode = append(c.initCode, codegen.Fragment(`if !@reflect.ValueOf(&%s).Elem().IsZero(){return 0,@fmt.Errorf("%%s: case input %%s must be the zero value",%q,%q)}`, expr, site, types.Unalias(t).String()))
	})
	if c.zeroInput && !c.linked {
		return at(p.Parent(), p.Pos(), "need a linked factory for zero case fields")
	}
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

// Only leaves survive in the snapshot. Once copied, pointer aliases
// address these cells and no longer depend on the caller's storage.
func (v *cell) setInput(expr string, zero func(types.Type, string)) {
	if codegen.ZeroCaseField(v.typ) {
		if zero != nil {
			zero(v.typ, expr)
		}
		return
	}
	switch t := v.typ.Underlying().(type) {
	case *types.Array:
		for i := range v.members {
			v.member(i).setInput(fmt.Sprintf("%s[%d]", expr, i), zero)
		}
	case *types.Struct:
		for i, child := range v.members {
			child.setInput(expr+"."+t.Field(i).Name(), zero)
		}
	default:
		v.input, v.initial = expr, nil
	}
}
