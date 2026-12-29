// Package typeinfo identifies generic and local types in SSA programs.
package typeinfo

import (
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// ParameterCache records which types mention an unbound type parameter.
// Each analysis starts with an empty map. Using the constraint for a
// parameter could give the value the wrong size and arithmetic.
type ParameterCache map[types.Type]bool

// Find returns the first result or operand type that still depends on
// a type parameter. The caller supplies ins.Operands to reuse its buffer.
func (c ParameterCache) Find(ins ssa.Instruction, operands []*ssa.Value) types.Type {
	if x, ok := ins.(ssa.Value); ok && x.Type() != nil && c.hasParam(x.Type()) {
		return x.Type()
	}
	for _, op := range operands {
		if op != nil && *op != nil && (*op).Type() != nil && c.hasParam((*op).Type()) {
			return (*op).Type()
		}
	}
	return nil
}

func (c ParameterCache) hasParam(t types.Type) bool {
	if found, ok := c[t]; ok {
		return found
	}
	found := typeMentions(t, func(t types.Type) bool {
		_, ok := t.(*types.TypeParam)
		return ok
	})
	c[t] = found
	return found
}

// typeMentions reports whether match accepts t or a type that t is written
// with, including type arguments. It does not look into the declaration of a
// named type, except for one declared in a function.
func typeMentions(t types.Type, match func(types.Type) bool) bool {
	seen := map[types.Type]bool{}
	var mentions func(types.Type) bool
	mentions = func(t types.Type) bool {
		t = types.Unalias(t)
		if seen[t] {
			return false
		}
		seen[t] = true
		if match(t) {
			return true
		}
		switch t := t.(type) {
		case *types.Named:
			for arg := range t.TypeArgs().Types() {
				if mentions(arg) {
					return true
				}
			}
			// A type declared in a generic function can use its parameters
			// without type arguments of its own.
			obj := t.Obj()
			return obj.Pkg() != nil && obj.Parent() != obj.Pkg().Scope() && mentions(t.Underlying())
		case *types.Map:
			return mentions(t.Key()) || mentions(t.Elem())
		case interface{ Elem() types.Type }: // pointer, slice, array or channel
			return mentions(t.Elem())
		case *types.Struct:
			for f := range t.Fields() {
				if mentions(f.Type()) {
					return true
				}
			}
		case *types.Tuple:
			for x := range t.Variables() {
				if mentions(x.Type()) {
					return true
				}
			}
		case *types.Signature:
			return mentions(t.Params()) || mentions(t.Results())
		case *types.Interface:
			for m := range t.Methods() {
				if mentions(m.Type()) {
					return true
				}
			}
		}
		return false
	}
	return mentions(t)
}
