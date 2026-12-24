package gosource

import "go/types"

// MayMatchMethod reports whether two methods with the same ID could
// have identical signatures after instantiation. Type parameters may
// occur on either side, as in an interface declared in a generic helper.
func MayMatchMethod(a, b *types.Signature) bool {
	return a.Variadic() == b.Variadic() &&
		mayMatchTuple(a.Params(), b.Params()) && mayMatchTuple(a.Results(), b.Results())
}

func mayMatchTuple(a, b *types.Tuple) bool {
	if a.Len() != b.Len() {
		return false
	}
	for i := range a.Len() {
		x, y := a.At(i).Type(), b.At(i).Type()
		if !types.Identical(x, y) && fixedType(x) && fixedType(y) {
			return false
		}
	}
	return true
}

// fixedType reports whether substituting type arguments cannot change t.
func fixedType(t types.Type) bool {
	switch t := types.Unalias(t).(type) {
	case *types.Basic:
		return true
	case *types.Named:
		// The origin and arguments determine identity. Following the
		// underlying type would also recurse through self references.
		for arg := range t.TypeArgs().Types() {
			if !fixedType(arg) {
				return false
			}
		}
		return true
	case *types.Map:
		return fixedType(t.Key()) && fixedType(t.Elem())
	case interface{ Elem() types.Type }:
		return fixedType(t.Elem())
	case *types.Struct:
		for field := range t.Fields() {
			if !fixedType(field.Type()) {
				return false
			}
		}
		return true
	case *types.Interface:
		for m := range t.Methods() {
			if !fixedType(m.Signature()) {
				return false
			}
		}
		return t.IsMethodSet()
	case *types.Signature:
		return fixedType(t.Params()) && fixedType(t.Results())
	case *types.Tuple:
		for v := range t.Variables() {
			if !fixedType(v.Type()) {
				return false
			}
		}
		return true
	}
	return false
}
