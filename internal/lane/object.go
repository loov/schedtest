package lane

import (
	"maps"
	"slices"

	"github.com/loov/schedtest/internal/compiler/flow"
	"golang.org/x/tools/go/ssa"
)

// Object stands for everything that one allocation in one calling context
// makes. Its cells hold what the scanned code stores there at any time.
type Object struct {
	alloc  ssa.Value
	Owner  Context         // the call that makes it, if it is known
	Cells  map[int64]*Fact // from the previous pass
	stores map[int64][]store
	zero   map[int64]bool // the cells that code may read before it stores there
	// Escaped tells that code the scan does not follow can reach the object.
	Escaped bool
}

func NewObject(alloc ssa.Value, owner Context) *Object {
	return &Object{alloc: alloc, Owner: owner, stores: map[int64][]store{}}
}

type store struct {
	*Fact
	ins ssa.Instruction
}

// Store records that the scanned code writes f at an offset of the object.
func (o *Object) Store(at int64, f *Fact, ins ssa.Instruction) {
	if len(f.Parts) > 0 && at >= 0 {
		for _, p := range f.Parts {
			o.Store(at+p.At, p.Fact, ins)
		}
		return
	}
	o.stores[at] = append(o.stores[at], store{f, ins})
}

// Unset reports whether code may read the word at an offset after base before it
// stores there.
func (o *Object) Unset(base, at int64) bool {
	if base >= 0 && !o.zero[-1] {
		return o.zero[base+at]
	}
	return len(o.zero) > 0
}

// Load returns what a read of n words at an offset gives.
func (c *Facts) Load(o *Object, at, n int64) *Fact {
	if o.Escaped {
		return c.Clean
	}
	if n > 1 {
		var parts []Part
		fixed := false
		for off, f := range o.Cells {
			if at < 0 || off < 0 {
				fixed = fixed || c.Tells(f)
			} else if off >= at && off < at+n {
				parts = append(parts, Part{off - at, f})
			}
		}
		return c.WithPosition(c.Structured(parts), &Fact{Fixed: fixed})
	}
	var f *Fact
	ok := true
	for off, cell := range o.Cells {
		if off == at || off < 0 || at < 0 {
			var one bool
			f, one = c.Join(f, cell)
			ok = ok && one
		}
	}
	if f == nil {
		return c.Clean
	}
	if !ok {
		return c.Intern(Fact{Index: true})
	}
	return f
}

// MixedIndex explains the loss of a consistent actor index at a merge.
const MixedIndex = "the actor index is mixed with another value"

// Settle turns the stores of a pass into the cells that the next pass reads and
// reports whether they changed.
func (c *Facts) Settle(o *Object, refuse func(ssa.Instruction, string), escape func(*Fact, ssa.Instruction, string)) bool {
	cells, zero := map[int64]*Fact{}, map[int64]bool{}
	for at, stores := range o.stores {
		var f *Fact
		index := false
		for _, s := range stores {
			next, ok := c.Join(f, s.Fact)
			if !ok {
				refuse(s.ins, MixedIndex)
			}
			if Lost(f, next) {
				escape(f, s.ins, MixedIndex)
			}
			if Lost(s.Fact, next) {
				escape(s.Fact, s.ins, MixedIndex)
			}
			f, index = next, index || s.Index
		}
		if at < 0 || !slices.ContainsFunc(stores, func(s store) bool { return initializes(s.ins, o.alloc) }) {
			zero[at] = true
		}
		if index && !slices.ContainsFunc(stores, func(s store) bool { return s.Index && initializes(s.ins, o.alloc) }) {
			refuse(stores[0].ins, "a variable gets the actor index after other uses")
		}
		if index && at < 0 {
			refuse(stores[0].ins, "the actor index is stored where the check does not follow it")
		}
		cells[at] = f
	}
	changed := len(cells) != len(o.Cells) || !maps.Equal(zero, o.zero)
	for at, f := range cells {
		changed = changed || o.Cells[at] != f
	}
	o.Cells, o.zero, o.stores = cells, zero, map[int64][]store{}
	return changed
}

// initializes reports whether a store runs before every other use of a variable,
// so that nothing reads the zero value it starts with.
func initializes(store ssa.Instruction, alloc ssa.Value) bool {
	a, ok := alloc.(*ssa.Alloc)
	if !ok || store.Parent() != a.Parent() {
		return false
	}
	return !slices.ContainsFunc(flow.Uses(a), func(use ssa.Instruction) bool {
		return !OnlyStores(use, a) && !precedes(store, use)
	})
}

// OnlyStores reports whether an instruction only writes to the variable x, or
// takes the address of a field for that.
func OnlyStores(use ssa.Instruction, x ssa.Value) bool {
	switch use := use.(type) {
	case *ssa.Store:
		return use.Addr == x
	case *ssa.FieldAddr:
		return !slices.ContainsFunc(flow.Uses(use), func(ref ssa.Instruction) bool { return !OnlyStores(ref, use) })
	}
	return false
}

// precedes reports whether a always runs before b.
func precedes(a, b ssa.Instruction) bool {
	if a.Block() != b.Block() {
		return a.Block().Dominates(b.Block())
	}
	instrs := a.Block().Instrs
	return slices.Index(instrs, a) < slices.Index(instrs, b)
}
