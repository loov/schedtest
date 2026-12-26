package schedtest

import (
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// laneTarget describes the variables that a pointer can lead to when the scan
// knows its type and not its value.
type laneTarget struct {
	typ types.Type // of the variable, or of the struct with the field
	// field is the number of the field that the pointer leads to, or -1 for a
	// whole variable.
	field int
	// elem tells that the pointer leads to elements of a slice or an array.
	elem bool
}

// target returns where a pointer leads by its type and by how the code computed
// it.
func (c *laneScan) target(ptr ssa.Value) laneTarget {
	switch x := ptr.(type) {
	case *ssa.FieldAddr:
		return laneTarget{c.canonical(x.X.Type().Underlying().(*types.Pointer).Elem()), x.Field, false}
	case *ssa.IndexAddr:
		return c.elementsOf(x.Type().Underlying().(*types.Pointer).Elem())
	}
	return c.variable(ptr.Type().Underlying().(*types.Pointer).Elem())
}

// variable returns the target of a pointer to t.
func (c *laneScan) variable(t types.Type) laneTarget {
	if _, ok := t.Underlying().(*types.Array); ok {
		return c.elementsOf(t)
	}
	return laneTarget{c.canonical(t), -1, false}
}

// elementsOf returns the target of a slice with elements of type t. An array
// stands for its elements, since a slice of it leads to them as well.
func (c *laneScan) elementsOf(t types.Type) laneTarget {
	for {
		a, ok := t.Underlying().(*types.Array)
		if !ok {
			return laneTarget{c.canonical(t), -1, true}
		}
		t = a.Elem()
	}
}

// findConversions looks for code that changes what a pointer of some type can lead
// to.
func (c *laneScan) findConversions() {
	c.converted = map[types.Type]bool{}
	for _, fn := range c.functions {
		for _, block := range fn.Blocks {
			for _, ins := range block.Instrs {
				if call, ok := ins.(ssa.CallInstruction); ok {
					fn, ok := call.Common().Value.(*ssa.Builtin)
					c.unsafeSlices = c.unsafeSlices || ok && fn.Name() == "Slice"
				}
				v, ok := ins.(ssa.Value)
				if !ok || len(ins.Operands(nil)) != 1 {
					continue
				}
				from, ok := (*ins.Operands(nil)[0]).Type().Underlying().(*types.Pointer)
				to, both := v.Type().Underlying().(*types.Pointer)
				switch ins.(type) {
				case *ssa.ChangeType, *ssa.Convert, *ssa.MultiConvert:
					if ok && both && !types.Identical(from.Elem(), to.Elem()) {
						c.converted[c.canonical(from.Elem())], c.converted[c.canonical(to.Elem())] = true, true
					}
				}
			}
		}
	}
}

// sameVariables reports whether a pointer to t can lead to a variable of type u. Go
// converts a pointer only if the types behind it have the same underlying type.
// A conversion of a struct can change the tags behind a pointer inside of it.
func (c *laneScan) sameVariables(t, u types.Type) bool {
	t, u = c.canonical(t), c.canonical(u)
	return types.IdenticalIgnoreTags(t, u) || (c.converted[t] || c.converted[u]) && types.IdenticalIgnoreTags(t.Underlying(), u.Underlying())
}

// includes reports whether the target can be, or contain, the setup word at addr.
// It follows the type of the allocation down to the word, since a pointer leads
// to one of the variables on the way or to none of them.
func (c *laneScan) includes(to laneTarget, addr int64) bool {
	obj := c.objectAt(addr)
	if obj == nil {
		return true
	}
	t, at := obj.elem, addr-obj.base
	if _, ok := t.(*backing); ok || t == opaque {
		return true
	}
	// Only a variable has a label, even if it is empty. It has elements if it is
	// a large global array, which the model stores by element, or if
	// unsafe.Slice makes a slice of it.
	_, variable := c.labels[obj.base]
	elem := !variable || c.unsafeSlices || obj.size > width(t)
	for {
		at %= width(t)
		same := c.sameVariables(to.typ, t)
		if same && to.field < 0 && (elem || !to.elem) {
			return true
		}
		if _, ok := specialKind(t); ok {
			return same // the model has a layout of its own
		}
		switch u := t.Underlying().(type) {
		case *types.Array:
			t, elem = u.Elem(), true
		case *types.Struct:
			if u.NumFields() == 0 {
				return same
			}
			k := u.NumFields() - 1
			for offset(u, k) > at {
				k--
			}
			if same && to.field == k {
				return true
			}
			t, at, elem = u.Field(k).Type(), at-offset(u, k), false
		default:
			return false
		}
	}
}

// changes reports whether an actor can write one of the n setup words at each
// address. What setup left there then says little.
func (c *laneScan) changes(vals []int64, n int64) bool {
	for _, addr := range vals {
		for at := addr; at < addr+n; at++ {
			if c.changed[at] || slices.ContainsFunc(c.changedTargets, func(to laneTarget) bool { return c.includes(to, at) }) {
				return true
			}
		}
	}
	return false
}

// writes records that an actor stores n words through a pointer, which leads to
// the target if the scan does not know its value.
func (b *laneBody) writes(ptr *laneFact, n int64, to laneTarget) {
	switch {
	case b.quiet || ptr.object != nil || ptr.null:
	case len(ptr.vals) > 0:
		for _, addr := range ptr.vals {
			b.writesAt(addr, n)
		}
	default:
		b.writesTo(to)
	}
}

func (b *laneBody) writesAt(addr, n int64) {
	for at := max(addr, 1); at < min(addr+n, b.fixedEnd); at++ {
		b.grew = b.grew || !b.changed[at]
		b.changed[at] = true
	}
}

func (b *laneBody) writesTo(to laneTarget) {
	if !slices.Contains(b.changedTargets, to) {
		b.changedTargets, b.grew = append(b.changedTargets, to), true
	}
}
