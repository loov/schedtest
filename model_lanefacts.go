package schedtest

import (
	"encoding/binary"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"github.com/loov/schedtest/internal/compiler/flow"
	"golang.org/x/tools/go/ssa"
)

// laneFact is what laneScan knows about a value. Equal facts share a pointer,
// and the empty fact stands for a value that the scan does not follow.
type laneFact struct {
	// vals holds the value in each scanned actor: an address, a slice header
	// or a closure that setup fixed, a constant, or a number computed from
	// the actor's own index.
	vals  []int64
	index bool // computed from the actor's own index
	leads bool // the address of a variable that holds an actor's index
	null  bool // the nil constant
	empty bool // that constant for a slice, which has a length
	maybe bool // the value can be nil instead of what the rest tells
	// object is what the value points to if the scanned code allocated it,
	// and offset the word in it, or -1 for an unknown one.
	object *laneObject
	offset int64
	// fn is a closure that the scanned code made and free what it captured.
	fn   *ssa.Function
	free []*laneFact
	// parts holds the known words of a struct or elements of a tuple.
	parts []lanePart
	// fixed tells that the value depends on the position of a lane.
	fixed bool
	// place tells that vals lead to a lane at some position. The value depends
	// on that position once the scan no longer knows vals.
	place bool
	// view tells that the value can lead to several lanes, such as a slice of
	// the slots. Code that reads all of them other than with a loop that the
	// scan accepts can depend on their order.
	view   bool
	choice int  // the number of the choice that a number comes from, or 0
	own    bool // an interface with a pointer to the own lane or the other of two
	id     int  // of the shared copy
}

// factKey identifies the contents of a fact.
type factKey struct {
	index, leads, null, empty, maybe, fixed, place, view, own bool
	object                                                    *laneObject
	offset                                                    int64
	fn                                                        *ssa.Function
	choice                                                    int
	lists                                                     string // vals, free and parts
}

type lanePart struct {
	at int64
	*laneFact
}

// laneObject stands for everything that one allocation in one calling context
// makes. Its cells hold what the scanned code stores there at any time.
type laneObject struct {
	alloc  ssa.Value
	owner  string              // the call that makes it, if it is known
	cells  map[int64]*laneFact // from the previous pass
	stores map[int64][]laneStore
	zero   map[int64]bool // the cells that code may read before it stores there
	// escaped tells that code the scan does not follow can reach the object.
	escaped bool
	group   laneGroup
}

type laneStore struct {
	*laneFact
	ins ssa.Instruction
}

// fact returns the shared copy of f.
func (c *laneScan) fact(f laneFact) *laneFact {
	var buf [128]byte
	lists := binary.AppendVarint(buf[:0], int64(len(f.vals)))
	for _, v := range f.vals {
		lists = binary.AppendVarint(lists, v)
	}
	lists = binary.AppendVarint(lists, int64(len(f.free)))
	for _, g := range f.free {
		lists = binary.AppendVarint(lists, int64(g.number()))
	}
	for _, p := range f.parts {
		lists = binary.AppendVarint(binary.AppendVarint(lists, p.at), int64(p.number()))
	}
	key := factKey{f.index, f.leads, f.null, f.empty, f.maybe, f.fixed, f.place, f.view, f.own, f.object, f.offset, f.fn, f.choice, ""}
	// Keep the temporary list key separate from the one the map owns.
	probe := key
	probe.lists = string(lists)
	if old := c.facts[probe]; old != nil {
		return old
	}
	saved := f
	saved.id = len(c.facts) + 1
	key.lists = string(lists)
	c.facts[key] = &saved
	return &saved
}

// number returns the number of a shared fact, or 0 for none.
func (f *laneFact) number() int {
	if f == nil {
		return 0
	}
	return f.id
}

// number returns the fact of a constant.
func (c *laneScan) number(n int64) *laneFact {
	return c.fact(laneFact{vals: slices.Repeat([]int64{n}, c.width())})
}

// same reports whether every actor has the same value.
func same(vals []int64) bool {
	for _, x := range vals {
		if x != vals[0] {
			return false
		}
	}
	return len(vals) > 0
}

// part returns what a struct or tuple holds at a position.
func (f *laneFact) part(at int64) *laneFact {
	for _, p := range f.parts {
		if p.at == at {
			return p.laneFact
		}
	}
	return nil
}

// structured packs the parts of a value, leaving out empty ones.
func (c *laneScan) structured(parts []lanePart) *laneFact {
	parts = slices.DeleteFunc(parts, func(p lanePart) bool { return p.laneFact == nil || p.laneFact == c.clean })
	if len(parts) == 0 {
		return c.clean
	}
	slices.SortFunc(parts, func(a, b lanePart) int { return int(a.at - b.at) })
	return c.fact(laneFact{parts: parts})
}

// holdsIndex reports whether a holder of the value can read the actor's index
// from it, other than by calling it.
func (f *laneFact) holdsIndex() bool {
	return f.contains(func(f *laneFact) bool { return f.index || f.leads }, true)
}

// contains follows parts and object cells, but not captured variables. A
// struct in a slice can refer back to the same slice through a field.
func (f *laneFact) contains(match func(*laneFact) bool, followEscaped bool) bool {
	seen := map[*laneObject]bool{}
	var walk func(*laneFact) bool
	walk = func(f *laneFact) bool {
		if match(f) {
			return true
		}
		if o := f.object; o != nil && !seen[o] && (followEscaped || !o.escaped) {
			seen[o] = true
			for _, cell := range o.cells {
				if walk(cell) {
					return true
				}
			}
		}
		return slices.ContainsFunc(f.parts, func(p lanePart) bool { return walk(p.laneFact) })
	}
	return walk(f)
}

// join returns what holds for a value that is either a or b. It reports false
// if only one of them comes from the index, or both in different ways.
func (c *laneScan) join(a, b *laneFact) (*laneFact, bool) {
	switch {
	case a == nil || a == b:
		return b, true
	case b == nil:
		return a, true
	case a.empty && b.vals != nil, b.empty && a.vals != nil:
		// Both lengths are possible.
	case a.null && !b.index && !b.leads:
		// Using a nil value panics, so only the other one matters.
		return c.orNil(b, a), true
	case b.null && !a.index && !a.leads:
		return c.orNil(a, b), true
	}
	f := laneFact{index: a.index, leads: a.leads, place: a.place && b.place, view: a.view || b.view, own: a.own || b.own, choice: a.choice, maybe: a.maybe || b.maybe || a.null || b.null}
	if a.index != b.index || a.leads != b.leads || (a.index || a.leads) && !slices.Equal(a.vals, b.vals) {
		return c.fact(laneFact{index: true}), false
	}
	if slices.Equal(a.vals, b.vals) {
		f.vals = a.vals
	}
	if a.object == b.object && a.object != nil {
		f.object, f.offset = a.object, a.offset
		if a.offset != b.offset {
			f.offset = -1
		}
	}
	if a.fn == b.fn && slices.Equal(a.free, b.free) {
		f.fn, f.free = a.fn, a.free
	}
	ok := true
	for _, p := range a.parts {
		q := b.part(p.at)
		if q == nil {
			q = c.clean
		}
		part, same := c.join(p.laneFact, q)
		ok = ok && same
		f.parts = append(f.parts, lanePart{p.at, part})
	}
	for _, p := range b.parts {
		if a.part(p.at) == nil {
			part, same := c.join(c.clean, p.laneFact)
			ok = ok && same
			f.parts = append(f.parts, lanePart{p.at, part})
		}
	}
	slices.SortFunc(f.parts, func(a, b lanePart) int { return int(a.at - b.at) })
	f.fixed = a.fixed || b.fixed
	for _, was := range []*laneFact{a, b} {
		if was.vals != nil && f.vals == nil || was.object != nil && (f.object == nil || f.offset < 0) || was.fn != nil && f.fn == nil {
			f.fixed = f.fixed || c.tells(was)
		}
	}
	if a.choice != b.choice {
		f.fixed, f.choice = f.fixed || c.named(a) || c.named(b), 0
	}
	return c.fact(f), ok
}

// settled returns f with what a value adds that it may be instead.
func (c *laneScan) settled(f, other *laneFact) *laneFact {
	next := *f
	next.fixed = f.fixed || other.fixed
	return c.fact(next)
}

// orNil returns f for a value that can also be nil.
func (c *laneScan) orNil(f, null *laneFact) *laneFact {
	next := *c.settled(f, null)
	next.maybe = !f.null
	return c.fact(next)
}

// lost reports whether a join of a fact dropped an object or a closure, whose
// uses the scan then no longer sees.
func lost(from, to *laneFact) bool {
	return from != nil && (from.object != nil && to.object == nil || from.fn != nil && to.fn == nil ||
		slices.ContainsFunc(from.parts, func(p lanePart) bool {
			if next := to.part(p.at); next != nil {
				return lost(p.laneFact, next)
			}
			return p.traced()
		}))
}

// traced reports whether the scan knows a variable or a closure in the value, so
// that it has to see every use.
func (f *laneFact) traced() bool {
	return f.object != nil || f.fn != nil || slices.ContainsFunc(f.parts, func(p lanePart) bool { return p.traced() })
}

// store records that the scanned code writes f at an offset of the object.
func (o *laneObject) store(at int64, f *laneFact, ins ssa.Instruction) {
	if len(f.parts) > 0 && at >= 0 {
		for _, p := range f.parts {
			o.store(at+p.at, p.laneFact, ins)
		}
		return
	}
	o.stores[at] = append(o.stores[at], laneStore{f, ins})
}

// split returns a struct or an array as the parts that its fields and elements
// hold, so that a read of one of them finds what is known of it.
func (c *laneScan) split(f *laneFact, t types.Type) *laneFact {
	n := width(t)
	if n < 2 {
		return f
	}
	var parts []lanePart
	leaves(t, 0, func(at int64, t types.Type) {
		for i := at; i < at+width(t); i++ {
			p := f.part(i)
			if p == nil {
				p = c.clean
			}
			if f.vals != nil {
				vals := make([]int64, len(f.vals))
				for k, id := range f.vals {
					vals[k] = c.values[id][i]
				}
				p = c.known(vals, t)
			}
			parts = append(parts, lanePart{i, c.settled(p, f)})
		}
	})
	return c.fact(laneFact{parts: parts})
}

// leaves calls visit for each value in t that is no struct or array, with its
// position after at.
func leaves(t types.Type, at int64, visit func(at int64, t types.Type)) {
	switch u := t.Underlying().(type) {
	case *types.Struct:
		if !opaqueType(t) {
			for field := range u.Fields() {
				leaves(field.Type(), at, visit)
				at += width(field.Type())
			}
			return
		}
	case *types.Array:
		for i := range u.Len() {
			leaves(u.Elem(), at+i*width(u.Elem()), visit)
		}
		return
	}
	visit(at, t)
}

// unset reports whether code may read the word at an offset after base before it
// stores there.
func (o *laneObject) unset(base, at int64) bool {
	if base >= 0 && !o.zero[-1] {
		return o.zero[base+at]
	}
	return len(o.zero) > 0
}

// load returns what a read of n words at an offset gives.
func (c *laneScan) loadObject(o *laneObject, at, n int64) *laneFact {
	if o.escaped {
		return c.clean
	}
	if n > 1 {
		var parts []lanePart
		fixed := false
		for off, f := range o.cells {
			if at < 0 || off < 0 {
				fixed = fixed || c.tells(f)
			} else if off >= at && off < at+n {
				parts = append(parts, lanePart{off - at, f})
			}
		}
		return c.settled(c.structured(parts), &laneFact{fixed: fixed})
	}
	var f *laneFact
	ok := true
	for off, cell := range o.cells {
		if off == at || off < 0 || at < 0 {
			var one bool
			f, one = c.join(f, cell)
			ok = ok && one
		}
	}
	if f == nil {
		return c.clean
	}
	if !ok {
		return c.fact(laneFact{index: true})
	}
	return f
}

// settle turns the stores of a pass into the cells that the next pass reads and
// reports whether they changed.
func (c *laneScan) settle(o *laneObject) bool {
	c.laneGroup = o.group
	cells, zero := map[int64]*laneFact{}, map[int64]bool{}
	for at, stores := range o.stores {
		var f *laneFact
		index := false
		for _, s := range stores {
			next, ok := c.join(f, s.laneFact)
			if !ok {
				c.refuse(s.ins, mixedIndex)
			}
			if lost(f, next) {
				c.escape(f, s.ins, mixedIndex)
			}
			if lost(s.laneFact, next) {
				c.escape(s.laneFact, s.ins, mixedIndex)
			}
			f, index = next, index || s.index
		}
		if at < 0 || !slices.ContainsFunc(stores, func(s laneStore) bool { return initializes(s.ins, o.alloc) }) {
			zero[at] = true
		}
		if index && !slices.ContainsFunc(stores, func(s laneStore) bool { return s.index && initializes(s.ins, o.alloc) }) {
			c.refuse(stores[0].ins, "a variable gets the actor index after other uses")
		}
		if index && at < 0 {
			c.refuse(stores[0].ins, "the actor index is stored where the check does not follow it")
		}
		cells[at] = f
	}
	changed := len(cells) != len(o.cells) || !maps.Equal(zero, o.zero)
	for at, f := range cells {
		changed = changed || o.cells[at] != f
	}
	o.cells, o.zero, o.stores = cells, zero, map[int64][]laneStore{}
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
		return !onlyStores(use, a) && !precedes(store, use)
	})
}

// onlyStores reports whether an instruction only writes to the variable x, or
// takes the address of a field for that.
func onlyStores(use ssa.Instruction, x ssa.Value) bool {
	switch use := use.(type) {
	case *ssa.Store:
		return use.Addr == x
	case *ssa.FieldAddr:
		return !slices.ContainsFunc(flow.Uses(use), func(ref ssa.Instruction) bool { return !onlyStores(ref, use) })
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

// calculate evaluates an integer operation on what the actors hold, or reports
// false.
func calculate(op token.Token, a, b []int64, t types.Type) ([]int64, bool) {
	out := make([]int64, len(a))
	for i := range a {
		x, y := a[i], b[i]
		switch op {
		case token.ADD:
			x += y
		case token.SUB:
			x -= y
		case token.MUL:
			x *= y
		case token.XOR:
			x ^= y
		case token.QUO, token.REM:
			if y <= 0 || x < 0 {
				return nil, false
			}
			if op == token.QUO {
				x /= y
			} else {
				x %= y
			}
		default:
			return nil, false
		}
		// Small numbers have the same value in every integer type.
		if x < 0 || x > 127 {
			return nil, false
		}
		out[i] = x
	}
	return out, hasInfo(t, types.IsInteger)
}

// comparison reports whether op compares two values.
func comparison(op token.Token) bool {
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	}
	return false
}
