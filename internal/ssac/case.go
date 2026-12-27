package ssac

import (
	"fmt"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// An input expression survives setup specialization. It can supply
// initial data but never determines the layout or the setup path.
type caseValue struct {
	ssa.Value
	typ  types.Type
	expr string
}

func (v *caseValue) Type() types.Type { return v.typ }

func (v *caseValue) field(i int) *caseValue {
	f := v.typ.Underlying().(*types.Struct).Field(i)
	return &caseValue{v.Value, f.Type(), v.expr + "." + f.Name()}
}

func (v *caseValue) element(i int) *caseValue {
	return &caseValue{v.Value, v.typ.Underlying().(*types.Array).Elem(), fmt.Sprintf("%s[%d]", v.expr, i)}
}

// Only name types that the generated package-level declaration can
// refer to. Reject unsupported inputs even if the setup ignores them.
func (s *setup) bindCase(param *ssa.Parameter) {
	t := types.Unalias(param.Type())
	var check func(types.Type)
	check = func(t types.Type) {
		s.charge(nil, 1)
		switch x := t.(type) {
		case *types.Named:
			obj := x.Obj()
			if _, ok := x.Underlying().(*types.Struct); !ok || obj.Parent() != s.root.Pkg.Pkg.Scope() ||
				x.TypeArgs().Len() != 0 || s.allowStruct == nil || !s.allowStruct(x) {
				fail(s.root, nil, "need a package-local case struct without contracts")
			}
			check(x.Underlying())
			return
		case *types.Struct:
			for field := range x.Fields() {
				if field.Name() == "_" || field.Embedded() {
					fail(s.root, nil, "need explicit case fields")
				}
				check(field.Type())
			}
			return
		case *types.Array:
			if scalar(x.Elem()) && x.Len() > 0 && x.Len() <= 1<<16 {
				return
			}
		case *types.Basic:
			if scalar(x) {
				return
			}
		}
		fail(s.root, nil, "unsupported case input "+t.String())
	}
	check(t)
	s.parameter = "inputSSA " + types.TypeString(t, func(*types.Package) string { return "" })
	s.values[param] = &caseValue{param, t, "inputSSA"}
}

// Use the same slots as ordinary setup stores. Later assignments can
// overwrite individual elements, and a load captures the old value.
func (s *setup) storeCase(x *ssa.Store, v *caseValue) {
	var store func(*caseValue, int, *record)
	store = func(v *caseValue, id int, r *record) {
		switch t := v.typ.Underlying().(type) {
		case *types.Struct:
			if r == nil || len(r.fields) != t.NumFields() {
				fail(s.root, x, "unknown case struct destination")
			}
			for i, child := range r.fields {
				store(v.field(i), child.slot, child)
			}
		case *types.Array:
			s.charge(x, int(t.Len()))
			for i := range int(t.Len()) {
				s.initialize(setupView{field: id, low: i, element: true}, v.element(i))
			}
		default:
			s.initialize(setupView{field: id}, v)
		}
	}
	if r := s.records[x.Addr]; r != nil {
		store(v, r.slot, r)
	} else if id, ok := s.fields[x.Addr]; ok {
		store(v, id, nil)
	} else if dst, ok := s.views.values[x.Addr]; ok && dst.element && scalar(v.typ) {
		s.initialize(dst, v)
	} else {
		fail(s.root, x, "unknown case destination")
	}
}

func (init initialValue) expression() string {
	if v, ok := init.value.(*caseValue); ok {
		return v.expr
	}
	return init.value.(*ssa.Const).Value.ExactString()
}
