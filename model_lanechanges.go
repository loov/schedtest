package schedtest

import (
	"go/types"
	"slices"

	"github.com/loov/schedtest/internal/lane"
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
				var src, dst ssa.Value
				switch x := ins.(type) {
				case *ssa.ChangeType:
					src, dst = x.X, x
				case *ssa.Convert:
					src, dst = x.X, x
				case *ssa.MultiConvert:
					src, dst = x.X, x
				default:
					continue
				}
				from, ok := src.Type().Underlying().(*types.Pointer)
				to, both := dst.Type().Underlying().(*types.Pointer)
				if ok && both && !types.Identical(from.Elem(), to.Elem()) {
					c.converted[c.canonical(from.Elem())], c.converted[c.canonical(to.Elem())] = true, true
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

// leadsToIndex reports whether a pointer that the scan does not know can lead to
// the captured index of a worker.
func (c *laneScan) leadsToIndex(to laneTarget) bool {
	return c.hidden && slices.ContainsFunc(c.indexed.captures, func(addr int64) bool { return addr != 0 && c.includes(to, addr) })
}

// readsTarget refuses a load through a pointer that the scan does not know if it
// can give a worker its index.
func (b *laneBody) readsTarget(ins ssa.Instruction, to laneTarget) {
	if b.worker() && b.leadsToIndex(to) {
		b.refuse(ins, "a pointer that the check does not follow can lead to the actor index")
	}
}

// readsBehind is readsTarget for an operation that can read everything that x
// points to.
func (b *laneBody) readsBehind(ins ssa.Instruction, x ssa.Value) {
	if f := b.value(x); b.hidden && b.worker() && f.Object == nil && f.Values == nil && !f.Null {
		b.pointees(x.Type(), func(to laneTarget) { b.readsTarget(ins, to) })
	}
}

// writes records that an actor stores n words through a pointer, which leads to
// the target if the scan does not know its value.
func (b *laneBody) writes(ins ssa.Instruction, ptr *lane.Fact, n int64, to laneTarget) {
	switch {
	case b.quiet || ptr.Object != nil || ptr.Null:
	case len(ptr.Values) > 0:
		for _, addr := range ptr.Values {
			b.writesAt(ins, addr, n)
		}
	default:
		b.writesTo(ins, to)
	}
}

func (b *laneBody) writesAt(ins ssa.Instruction, addr, n int64) {
	for at := max(addr, 1); at < min(addr+n, b.fixedEnd); at++ {
		if b.capture(at) >= 0 {
			b.refuse(ins, "the actor index changes")
		}
		b.grew = b.grew || !b.changed[at]
		b.changed[at] = true
	}
}

func (b *laneBody) writesTo(ins ssa.Instruction, to laneTarget) {
	if b.leadsToIndex(to) {
		b.refuse(ins, "a pointer that the check does not follow can change the actor index")
	}
	if !slices.Contains(b.changedTargets, to) {
		b.changedTargets, b.grew = append(b.changedTargets, to), true
	}
}

// fills records that an operation stores elements of a slice, or with spare the
// elements between its length and its capacity.
func (b *laneBody) fills(ins ssa.Instruction, x ssa.Value, spare bool) {
	s, ok := x.Type().Underlying().(*types.Slice)
	if f := b.value(x); !ok || b.quiet || f.Object != nil || f.Null {
		return // a map has no setup words that the scan trusts
	} else if len(f.Values) == 0 {
		b.writesTo(ins, b.elementsOf(s.Elem()))
	} else {
		size := width(s.Elem())
		for _, id := range f.Values {
			base, n, most := b.values[id][0], b.values[id][1], b.values[id][2]
			if spare {
				base, n = base+n*size, most-n
			}
			b.writesAt(ins, base, n*size)
		}
	}
}

// writes reports whether the operation can store in what its argument i leads to.
func (op *intrinsic) writes(i int) bool {
	switch {
	case op.has(writesNone | computes | computesPlain):
		return false
	case op.has(writesFirst):
		return i == 0
	case op.has(writesSecond):
		return i == 1
	}
	return true
}

// writesArguments records what a modeled call can store through its arguments.
// An operation without a flag counts as one that writes to everything that
// they point to.
func (b *laneBody) writesArguments(ins ssa.Instruction, op *intrinsic, args []ssa.Value) {
	if b.quiet {
		return
	}
	for i, x := range args {
		if !op.writes(i) {
			continue
		}
		if box, ok := x.(*ssa.MakeInterface); ok {
			x = box.X
		}
		f := b.value(x)
		switch t := x.Type().Underlying().(type) {
		case *types.Pointer:
			if special(t.Elem()) == "sync.Cond" && len(f.Values) > 0 {
				// No operation changes L, which says what Wait runs.
				for _, addr := range f.Values {
					b.writesAt(ins, addr, condLocker)
					b.writesAt(ins, addr+condLocker+1, width(t.Elem())-condLocker-1)
				}
				continue
			}
			b.writes(ins, f, width(t.Elem()), b.target(x))
		case *types.Slice:
			b.fills(ins, x, false)
		default:
			if f.Object == nil && !f.Null {
				b.pointees(x.Type(), func(to laneTarget) { b.writesTo(ins, to) })
			}
		}
	}
}

// pointees calls visit for the targets of all pointers and slices in a value of
// type t.
func (c *laneScan) pointees(t types.Type, visit func(laneTarget)) {
	seen := map[types.Type]bool{} // a struct in an interface can hold the interface
	var walk func(t types.Type) bool
	walk = func(t types.Type) bool {
		if t = c.canonical(t); seen[t] {
			return false
		}
		seen[t] = true
		switch u := t.Underlying().(type) {
		case *types.Pointer:
			visit(c.variable(u.Elem()))
		case *types.Slice:
			visit(c.elementsOf(u.Elem()))
		case *types.Array:
			walk(u.Elem())
		case *types.Struct:
			for f := range u.Fields() {
				walk(f.Type())
			}
		case *types.Interface:
			c.boxes(t, walk)
		}
		return false
	}
	walk(t)
}
