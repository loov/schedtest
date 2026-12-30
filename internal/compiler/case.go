package compiler

import (
	"fmt"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// zeroCaseField identifies library fields with an all-zero value in the
// model. Importing their internal fields or copying a lock into the
// snapshot would expose the host implementation.
func zeroCaseField(t types.Type) bool {
	return isMutex(t) || isRWMutex(t) || isWaitGroup(t) || atomicScalar(t) != nil || isOnce(t) || isTime(t)
}

// caseLayout returns a type the generated factory can name. Spell out
// local and instantiated roots, preserving tags and embedded fields.
// A nested named field must retain its identity for the conversion.
func caseLayout(param *ssa.Parameter, allow func(*types.Named) bool, budget *int) (types.Type, error) {
	pkg := param.Parent().Pkg.Pkg
	t := types.Unalias(param.Type())
	ptr, indirect := t.(*types.Pointer)
	if indirect {
		t = types.Unalias(ptr.Elem())
	}
	visible := func(x *types.Named) bool {
		return x.Obj().Parent() == pkg.Scope() && x.TypeArgs().Len() == 0
	}
	root, named := t.(*types.Named)
	var check func(types.Type, bool) (types.Type, error)
	check = func(t types.Type, spell bool) (types.Type, error) {
		*budget--
		if *budget < 0 {
			return nil, fmt.Errorf("setup exceeds expansion budget")
		}
		switch x := types.Unalias(t).(type) {
		case *types.Named:
			if x.Obj().Pkg() != pkg || allow == nil || !allow(x) {
				return nil, fmt.Errorf("need a package-local case type without contracts")
			}
			if x == root && basicScalar(x.Underlying()) {
				return x.Underlying(), nil
			}
			if _, ok := x.Underlying().(*types.Struct); !ok {
				return nil, fmt.Errorf("need a scalar or struct case")
			}
			if spell && !visible(x) {
				if x != root {
					return nil, fmt.Errorf("cannot name nested case field type")
				}
				return check(x.Underlying(), true)
			}
			_, err := check(x.Underlying(), false)
			return x, err
		case *types.Struct:
			var fields []*types.Var
			var tags []string
			for field := range x.Fields() {
				_, alias := field.Type().(*types.Alias)
				if field.Name() == "_" || spell && field.Embedded() && alias {
					return nil, fmt.Errorf("need explicit case fields")
				}
				if indirect && named && visible(root) && zeroCaseField(field.Type()) {
					*budget--
					if *budget < 0 {
						return nil, fmt.Errorf("setup exceeds expansion budget")
					}
					continue
				}
				ft, err := check(field.Type(), spell)
				if err != nil {
					return nil, err
				}
				if spell {
					tags = append(tags, x.Tag(len(fields)))
					fields = append(fields, types.NewField(field.Pos(), field.Pkg(), field.Name(), ft, field.Embedded()))
				}
			}
			if spell {
				return types.NewStruct(fields, tags), nil
			}
			return x, nil
		case *types.Array:
			if recordArray(x) {
				elem, err := check(x.Elem(), spell)
				if err != nil {
					return nil, err
				}
				return types.NewArray(elem, x.Len()), nil
			}
			if scalarArray(x) {
				return x, nil
			}
		case *types.Basic:
			if basicScalar(x) {
				return x, nil
			}
		}
		return nil, fmt.Errorf("unsupported case input %s", t)
	}
	return check(t, true)
}
