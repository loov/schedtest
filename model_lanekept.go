package schedtest

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// Two states share a key if trading lanes turns one into the other. That is
// safe if every step does the same to both, up to the same trade. So the scan
// follows the values that depend on the position of a lane, such as slots[0].
// No lanes trade places if one of them decides a branch or a failure, or reaches
// memory or a later step.
//
// A loop over all lanes has to have one of the forms that laneLoop accepts.
// Then its results are the same for every order of the lanes, and what it reads
// from the lane of an iteration is no different from what the state names. If a
// loop has another form, no lanes trade places.

// laneVisits is the part of the scan that all functions share.
type laneVisits struct {
	found string // position of the first code that tells the lanes apart
	// reads tells that an actor reads lanes by position. A panic that ends
	// such a loop shows the position to the code that recovers.
	reads    bool
	recovers string // position of a call of recover
	told     string // position of a panic that shows an actor index
	// choices tells by number which choices select a lane. Later passes have
	// to know.
	choices   []bool
	choiceIDs map[string]int
	laneTypes []types.Type
	// laneParts holds the types of everything in the lanes that a pointer can
	// lead to. If laneObjects is set, a lane has a channel, a map or the like.
	laneParts   map[types.Type]bool
	laneObjects bool
	leading     map[types.Type]bool // see refersToLanes
	listing     map[types.Type]bool // see lists
	// initial gives the lanes that setup words name, and hiddenTypes the types
	// of these words. A state does not name the lanes until the words change.
	// If opaque is set, some lie where only modeled operations read them.
	initial      map[int64]laneCell
	matching     map[[2]int64]bool // tables by address and element size
	hiddenTypes  map[types.Type]bool
	opaque       bool
	hiddenErrors bool // an error node of setup leads to a lane
	codes        map[*ssa.Function]*laneCode
}

func (c *laneScan) startVisits() {
	c.choices, c.choiceIDs = []bool{false}, map[string]int{}
	c.leading, c.listing, c.codes = map[types.Type]bool{}, map[types.Type]bool{}, map[*ssa.Function]*laneCode{}
	c.initial, c.hiddenTypes, c.matching = map[int64]laneCell{}, map[types.Type]bool{}, map[[2]int64]bool{}
	c.laneParts = map[types.Type]bool{}
	for addr, set := range c.indexed.names {
		if set == 0 {
			continue
		}
		if typ := c.laneType(int64(addr)); typ == nil {
			c.laneObjects = true
		} else if !slices.Contains(c.laneTypes, typ) {
			c.laneTypes = append(c.laneTypes, typ)
			c.addParts(typ)
		}
	}
	for _, cell := range c.indexed.cells {
		if cell.lanes != 0 {
			c.initial[cell.addr] = cell
			c.hiddenTypes[c.canonical(cell.typ)] = true
			b, inside := c.image.objects[c.objectAt(cell.addr)].elem.(*backing)
			c.opaque = c.opaque || inside || special(cell.typ) != ""
			c.hiddenErrors = c.hiddenErrors || inside && b.kind == errorStorage
		}
	}
}

func (c *laneScan) addParts(t types.Type) {
	c.laneParts[c.canonical(t)] = true
	switch u := t.Underlying().(type) {
	case *types.Array:
		c.addParts(u.Elem())
	case *types.Struct:
		for f := range u.Fields() {
			c.addParts(f.Type())
		}
	}
}

func (c *laneScan) resetVisits() {
	c.found, c.reads, c.recovers, c.told = "", false, "", ""
	c.indexed.roles, c.indexed.captured = map[*ssa.Function]map[int]*laneRole{}, map[*ssa.Function]map[int]*laneRole{}
}

func (c *laneScan) finishVisits() {
	if c.reads && c.recovers != "" {
		c.visits(c.recovers)
	}
	if c.gaveUp {
		c.visits("code too large to follow")
	}
	if c.told != "" && c.image.recovers && c.reason == "" {
		c.reason = c.told + ": the program can recover a panic that shows the actor index"
	}
	c.indexed.scan = c.found
}

// visits records code that tells the lanes apart.
func (c *laneScan) visits(at string) {
	if !c.quiet && c.found == "" {
		c.found = at
	}
}

// named reports whether a number came from a choice that selects a lane. The
// state shows the lane only as long as an actor holds the number itself.
func (c *laneScan) named(f *laneFact) bool { return c.choices[f.choice] }

// holds reports whether a value, or what it leads to, depends on the position of
// a lane.
func (c *laneScan) holds(f *laneFact) bool { return c.within(f, c.named) }

// tells reports whether an actor can tell the position of a lane from a value
// that may be this one or another.
func (c *laneScan) tells(f *laneFact) bool {
	known := func(f *laneFact) bool { return f.place || c.named(f) }
	return known(f) || c.within(f, known)
}

// ordered reports whether code that reads everything that a value leads to can
// depend on the order of the lanes. A closure reads nothing until it runs, and
// the scan looks at its code.
func (c *laneScan) ordered(f *laneFact) bool {
	seen := map[*laneObject]bool{}
	var walk func(f *laneFact) bool
	walk = func(f *laneFact) bool {
		if o := f.object; o != nil && !seen[o] {
			seen[o] = true
			for _, cell := range o.cells {
				if walk(cell) {
					return true
				}
			}
		}
		return f.view || slices.ContainsFunc(f.parts, func(p lanePart) bool { return walk(p.laneFact) })
	}
	return walk(f)
}

// carries reports whether memory that gets a value leads to a lane because of
// its position. What a closure captured does not count, since the scan looks at
// its code with these values.
func (c *laneScan) carries(f *laneFact) bool {
	if f.fn != nil {
		return c.holds(f)
	}
	return f.place || c.named(f) || c.holds(f) || f.object != nil && !f.object.escaped && c.carriesAny(f.object, map[*laneObject]bool{}) ||
		slices.ContainsFunc(f.parts, func(p lanePart) bool { return c.carries(p.laneFact) })
}

func (c *laneScan) carriesAny(o *laneObject, seen map[*laneObject]bool) bool {
	if seen[o] {
		return false
	}
	seen[o] = true
	for _, f := range o.cells {
		if f.object == nil && c.carries(f) || f.object != nil && c.carriesAny(f.object, seen) {
			return true
		}
	}
	return false
}

// within reports whether a value depends on the position of a lane, or if it
// leads to one that does or that is accepted.
func (c *laneScan) within(f *laneFact, accept func(*laneFact) bool) bool {
	seen := map[*laneObject]bool{}
	var walk func(*laneFact) bool
	inner := func(f *laneFact) bool { return accept(f) || walk(f) }
	walk = func(f *laneFact) bool {
		if o := f.object; o != nil && !seen[o] {
			seen[o] = true
			for _, cell := range o.cells {
				if inner(cell) {
					return true
				}
			}
		}
		return f.fixed || slices.ContainsFunc(f.free, inner) || slices.ContainsFunc(f.parts, func(p lanePart) bool { return inner(p.laneFact) })
	}
	return walk(f)
}

// outlives handles a value that goes to memory that a later step can read.
func (c *laneScan) outlives(f *laneFact, ins ssa.Instruction) {
	if c.carries(f) {
		c.visits(position(ins))
	}
}

// laneType returns the type of the variable at addr that belongs to one lane, or
// nil for a channel, a map or the like. Lanes can lie in an array inside a
// larger variable.
func (c *laneScan) laneType(addr int64) types.Type {
	i := c.objectAt(addr)
	if i < 0 {
		return nil
	}
	at, typ := c.image.objects[i].base, c.image.objects[i].elem
	if _, ok := typ.(*backing); ok {
		return nil
	}
	for {
		size := width(typ)
		at += (addr - at) / size * size // the element of a slice or an array
		if special(typ) != "" {
			return c.canonical(typ)
		}
		if a, ok := typ.Underlying().(*types.Array); ok {
			typ = a.Elem()
			continue
		}
		record, ok := typ.Underlying().(*types.Struct)
		if set := c.names(at, size); !ok || set&(set-1) == 0 {
			return c.canonical(typ)
		}
		k := record.NumFields() - 1
		for at+offset(record, k) > addr {
			k--
		}
		at, typ = at+offset(record, k), record.Field(k).Type()
	}
}

// leadsToLanes reports whether a value of type t is data of a lane, or can refer
// to some.
func (c *laneScan) leadsToLanes(t types.Type) bool { return c.isLane(t) || c.refersToLanes(t) }

// isLane reports whether t is the type of a slot or of other data that belongs
// to a lane.
func (c *laneScan) isLane(t types.Type) bool {
	for {
		a, ok := t.Underlying().(*types.Array)
		if !ok || special(t) != "" {
			return slices.Contains(c.laneTypes, c.canonical(t))
		}
		t = a.Elem()
	}
}

// refersToLanes reports whether a value of type t can refer to a lane.
func (c *laneScan) refersToLanes(t types.Type) bool {
	return c.reaches(c.leading, t, c.isLane, c.isLane)
}

// lists reports whether a value of type t can lead to several lanes in the order
// of their positions.
func (c *laneScan) lists(t types.Type) bool {
	return c.reaches(c.listing, t, func(types.Type) bool { return false }, c.leadsToLanes) || c.arrays(t, c.refersToLanes)
}

// reaches reports whether following a value of type t can end at a word that
// setup filled with a reference to a lane, or at a variable of a type that one
// accepts or at several elements of a type that many accepts.
func (c *laneScan) reaches(cache map[types.Type]bool, t types.Type, one, many func(elem types.Type) bool) bool {
	if t = c.canonical(t); t == nil {
		return false
	}
	if known, ok := cache[t]; ok {
		return known
	}
	seen := map[types.Type]bool{}
	var walk func(t types.Type) bool
	walk = func(t types.Type) bool {
		if t = c.canonical(t); seen[t] {
			return false
		}
		seen[t] = true
		if c.hiddenTypes[t] {
			return true
		}
		if ptr, ok := t.Underlying().(*types.Pointer); special(t) != "" || ok && special(ptr.Elem()) != "" {
			// A lock, a timer or an atomic. What an atomic holds is unknown
			// when code loads it.
			return types.IsInterface(t) && c.boxes(t, walk)
		}
		switch u := t.Underlying().(type) {
		case *types.Basic, *types.Signature:
			return false // the scan looks at the code of every function
		case *types.Pointer:
			return one(u.Elem()) || c.arrays(u.Elem(), many) || walk(u.Elem())
		case *types.Slice:
			return many(u.Elem()) || walk(u.Elem())
		case *types.Array:
			return walk(u.Elem())
		case *types.Map:
			return many(u.Elem()) || walk(u.Key()) || walk(u.Elem())
		case *types.Chan:
			return walk(u.Elem())
		case *types.Struct:
			for f := range u.Fields() {
				if walk(f.Type()) {
					return true
				}
			}
			return false
		case *types.Tuple:
			return slices.ContainsFunc(slices.Collect(u.Variables()), func(v *types.Var) bool { return walk(v.Type()) })
		case *types.Interface:
			return c.boxes(t, walk)
		}
		return true
	}
	r := walk(t)
	cache[t] = r
	return r
}

// arrays reports whether is holds for the elements of an array in a value of type
// t.
func (c *laneScan) arrays(t types.Type, is func(elem types.Type) bool) bool {
	if special(t) != "" {
		return false
	}
	switch u := t.Underlying().(type) {
	case *types.Array:
		return u.Len() > 1 && is(u.Elem()) || c.arrays(u.Elem(), is)
	case *types.Struct:
		return slices.ContainsFunc(slices.Collect(u.Fields()), func(f *types.Var) bool { return c.arrays(f.Type(), is) })
	}
	return false
}

// boxes reports whether is holds for a type that the program converts to the
// interface t.
func (c *laneScan) boxes(t types.Type, is func(types.Type) bool) bool {
	return slices.ContainsFunc(c.tables, func(d dispatch) bool {
		return types.Implements(d.typ, t.Underlying().(*types.Interface)) && is(d.typ)
	})
}

// hides reports whether a value of type t has a word like one that setup filled
// with a reference to a lane.
func (c *laneScan) hides(t types.Type) bool {
	return slices.ContainsFunc(c.traceLayout(t).cells, func(r rootCell) bool { return c.hiddenTypes[c.canonical(r.typ)] })
}

// typed returns f with what follows from the type of the value for place and
// view. Every value gets them here, and a type that says nothing about the lanes
// is the only reason to leave them out.
func (c *laneScan) typed(f laneFact, t types.Type) laneFact {
	if basic, ok := t.Underlying().(*types.Basic); f.null || f.index || ok && basic.Kind() != types.UnsafePointer {
		return f
	}
	f.place = f.vals != nil && f.fn == nil && c.positional(t, f.vals)
	switch {
	case f.vals != nil:
		f.view = f.fn == nil && c.viewed(t, f.vals)
	case f.object == nil && f.fn == nil && len(f.parts) == 0 && !f.own:
		f.view = f.view || c.lists(t)
	}
	return f
}

// reference is an address with the number of words behind it.
type reference struct{ addr, size int64 }

// references lists the memory that a value of type t refers to directly.
func (c *laneScan) references(t types.Type, x int64) []reference {
	var out []reference
	c.visiting(func(addr, size int64) int64 {
		out = append(out, reference{addr, size})
		return addr
	}).value(t, x)
	return out
}

// positional reports whether what the scanned actors hold refers to lanes at
// certain positions. No reference may name a lane, unless each worker has one to
// its own or to the other of two. A reference to other memory that leads to a
// lane does not count, since the type of the word that names the lane shows in
// hides or unpacks when code reads it.
func (c *laneScan) positional(t types.Type, vals []int64) bool {
	refs := make([][]reference, len(vals))
	for i, x := range vals {
		if refs[i] = c.references(t, x); len(refs[i]) != len(refs[0]) {
			return true
		}
	}
	for k := range refs[0] {
		if !c.alike(vals, func(i int) laneSet { return c.names(refs[i][k].addr, refs[i][k].size) }) {
			return true
		}
	}
	return false
}

// viewed reports whether what the scanned actors hold leads to several lanes.
func (c *laneScan) viewed(t types.Type, vals []int64) bool {
	for _, x := range vals {
		for _, r := range c.references(t, x) {
			if set := c.names(r.addr, r.size); set&(set-1) != 0 {
				return true
			}
			i := c.objectAt(r.addr)
			if i < 0 {
				continue
			}
			// The words behind it can lead further, and change.
			if _, ok := c.image.objects[i].elem.(*backing); ok || len(c.traceLayout(c.image.objects[i].elem).cells) > 0 {
				if c.lists(t) {
					return true
				}
			}
		}
	}
	return false
}

// names returns the lanes that the n setup words at addr name. The lanes divide a
// Scratch slice evenly. If that is impossible, an element counts as part of a
// lane once a worker selects it with its index.
func (c *laneScan) names(addr, n int64) laneSet {
	var set laneSet
	for at := max(addr, 0); at < min(addr+n, int64(len(c.indexed.names))); at++ {
		set |= c.indexed.names[at]
	}
	for _, r := range c.scratchRanges {
		size := r.size / int64(c.indexed.n)
		even := size*int64(c.indexed.n) == r.size
		for at := max(addr, r.base); at < min(addr+n, r.base+r.size); at++ {
			if even {
				set |= 1 << ((at - r.base) / size)
			} else if own := c.indexed.scratchOwn[at]; own != 0 {
				set |= own & -own // if several share it, any one makes it a position
			}
		}
	}
	return set
}

// placed reports whether x points into lanes at positions that setup fixed,
// unless every worker finds its own or that of the other of two.
func (b *laneBody) placed(x ssa.Value) bool {
	f := b.value(x)
	return f.vals != nil && !f.index && b.positional(x.Type(), f.vals)
}

// alike reports whether setup addresses belong to no lane, or to all of them, or
// each worker has that of its own or of the other of two. of gives the lanes for
// each actor.
func (c *laneScan) alike(vals []int64, of func(i int) laneSet) bool {
	none, own, other := true, c.members != nil, c.members != nil && c.indexed.n == 2
	for i := range vals {
		set := of(i)
		none = none && (set == 0 || set == c.indexed.all)
		own = own && set == 1<<c.members[i]
		other = other && set == 1<<(1-c.members[i])
	}
	return none || own || other
}

// readsFixed reports whether n words at setup addresses lie in lanes at fixed
// positions.
func (c *laneScan) readsFixed(vals []int64, n int64) bool {
	for at := range n {
		if !c.alike(vals, func(i int) laneSet { return c.names(vals[i]+at, 1) }) {
			return true
		}
	}
	return false
}

// leads returns the lanes that n setup words name or refer to.
func (c *laneScan) leads(addr, n int64) laneSet {
	set := c.names(addr, n)
	for at := addr; at < addr+n; at++ {
		set |= c.initial[at].lanes
	}
	return set
}

// table reports whether a slice has one element for each lane, and all are alike.
// A table outside the lanes stays where it is when lanes trade places.
func (c *laneScan) table(base, n []int64, size int64) bool {
	if !same(base) || n[0] != int64(c.indexed.n) {
		return false
	}
	key := [2]int64{base[0], size}
	known, ok := c.matching[key]
	if !ok {
		addrs := make([]int64, n[0])
		for i := range addrs {
			addrs[i] = base[0] + int64(i)*size
		}
		known = size > 0 && c.corresponds(addrs, size, map[string]bool{})
		c.matching[key] = known
	}
	return known
}

// corresponds reports whether the n words at an address for each lane belong to
// that lane, and are the same after setup but for references to corresponding
// data. A change to one of them pins its lane.
func (c *laneScan) corresponds(addrs []int64, n int64, seen map[string]bool) bool {
	for at := range n {
		var first, refs []int64
		var elem types.Type
		for i, addr := range addrs {
			addr += at
			if c.names(addr, 1) != 1<<i && c.initial[addr].lanes != 1<<i {
				return false
			}
			word := []int64{c.load(addr)}
			if lane, _ := c.indexed.column(addr); lane >= 0 {
				word = nil
			} else if place := c.indexed.place[addr]; place != 0 {
				word = []int64{-2, place}
			} else if cell, ok := c.initial[addr]; ok {
				word[0] = c.visiting(func(to, size int64) int64 {
					if own := c.indexed.local(to, size, i); own != 0 {
						return own
					}
					if ptr, ok := cell.typ.Underlying().(*types.Pointer); ok && special(cell.typ) == "" && c.names(to, 1) == 1<<i {
						elem, refs = ptr.Elem(), append(refs, to)
						return -1
					}
					return to
				}).word(cell.kind, cell.typ, cell.initial)
			}
			if i == 0 {
				first = word
			} else if !slices.Equal(first, word) {
				return false
			}
		}
		if key := fmt.Sprint(refs); len(refs) > 0 && !seen[key] {
			seen[key] = true
			if len(refs) != len(addrs) || !c.corresponds(refs, width(elem), seen) {
				return false
			}
		}
	}
	return true
}

// bodyVisits is the part of the analysis of one call.
type bodyVisits struct {
	acting   map[ssa.Instruction]bool // that change something outside the call
	failing  map[ssa.Instruction]bool // that can end the run
	loops    map[*laneNest]bool       // over all lanes that select them
	deferred bool                     // a deferred call can suspend the actor
}

// copied returns what a copy of the elements of x holds.
func (b *laneBody) copied(ins ssa.Instruction, x ssa.Value) *laneFact {
	f := b.value(x)
	if f.object != nil {
		f = b.read(ins, f.object, -1, 1)
	}
	s, ok := x.Type().Underlying().(*types.Slice)
	if !ok {
		return f
	}
	if f.null || b.value(x).object != nil {
		return f
	}
	base, n := b.elements(x)
	lanes := f.fixed || base == nil && b.leadsToLanes(s.Elem())
	for i := range base {
		lanes = lanes || b.leads(base[i], n[i]*width(s.Elem())) != 0
	}
	return b.fact(b.typed(laneFact{fixed: lanes}, s.Elem()))
}

// visit adds to the result f of an instruction whether it depends on the
// position of a lane, and records what the instruction does.
func (b *laneBody) visit(ins ssa.Instruction, f *laneFact) *laneFact {
	if f == nil {
		return nil // a phi before the code that computes its edges
	}
	next := *f
	acts, fails := false, b.panics(ins)
	for _, x := range operandsOf(ins) {
		o := b.value(x)
		next.fixed = next.fixed || o.fixed || b.named(o)
		switch ins.(type) {
		case *ssa.FieldAddr, *ssa.IndexAddr, *ssa.Slice, *ssa.Phi:
			// They keep what they know of a value, see eval, or join it.
		default:
			next.fixed = next.fixed || b.tells(o)
		}
	}
	switch x := ins.(type) {
	case *ssa.Store:
		acts = b.visitStore(x)
	case *ssa.If:
		if b.value(x.Cond).fixed {
			// Nothing may treat one position differently, even within a step. So
			// what the branch decides needs no look.
			at := ssa.Instruction(x)
			if cond, ok := x.Cond.(ssa.Instruction); ok {
				at = cond // a branch has no position
			}
			b.visits(position(at))
		}
	case *ssa.MakeClosure, *ssa.Return:
		return f
	case *ssa.Phi:
		next.fixed = f.fixed
		for i, p := range x.Block().Preds {
			next.fixed = next.fixed || f.vals == nil && f.object == nil && f.fn == nil && b.tells(b.value(x.Edges[i]))
			if x.Block().Dominates(p) && hasInfo(x.Type(), types.IsInteger) {
				next.vals = nil // a counter does not keep its first value
			}
		}
	case *ssa.Extract:
		if o := b.value(x.Tuple); o.part(int64(x.Index)) != nil {
			next.fixed = o.fixed || b.holds(f)
		}
	case *ssa.ChangeType:
		o := b.value(x.X)
		next.fixed, next.choice = o.fixed, o.choice
	case *ssa.Convert:
		o := b.value(x.X)
		next.fixed = o.fixed || b.ordered(o) || !hasInfo(x.X.Type(), types.IsInteger) && b.tells(o)
		next.choice = o.choice
	case *ssa.Field:
		// The scan knows the field as well as the struct.
		o := b.value(x.X)
		next.fixed = o.fixed || b.holds(f)
	case *ssa.IndexAddr:
		next.fixed = b.visitIndex(x, f)
	case *ssa.UnOp:
		if x.Op == token.MUL {
			next.fixed = b.visitLoad(x, f)
		}
		acts = x.Op == token.ARROW
	case *ssa.BinOp:
		next.fixed = b.visitBinOp(x)
	case *ssa.MakeInterface:
		next.own = b.ownPointer(x.X)
		next.view = b.value(x.X).view
	case *ssa.Lookup:
		if m, ok := x.X.Type().Underlying().(*types.Map); ok {
			b.keyed(ins, m, x.Index)
		}
	case *ssa.MapUpdate:
		acts = true
		b.keyed(ins, x.Map.Type().Underlying().(*types.Map), x.Key)
	case ssa.CallInstruction:
		next.fixed, acts, fails = b.visitCall(x, f.fixed, &next)
	case *ssa.Panic:
		b.reads = b.reads || !b.quiet && b.tells(b.value(x.X)) // see recovers
	case *ssa.Index:
		next.fixed = next.fixed || b.tells(b.value(x.X))
	case *ssa.Send, *ssa.Select, *ssa.RunDefers:
		acts = true
	}
	if acts && !b.follows(ins) && slices.ContainsFunc(operandsOf(ins), func(v ssa.Value) bool { return b.carries(b.value(v)) }) || b.breaks(ins, fails) {
		b.visits(position(ins))
	}
	b.acting[ins], b.failing[ins] = acts, fails
	if _, ok := ins.(ssa.Value); !ok {
		return f
	}
	next.fixed = next.fixed && !next.index
	if b.opaque && b.unpacks(ins) {
		next.fixed, b.reads = true, b.reads || !b.quiet
	}
	if x, ok := ins.(*ssa.MakeInterface); ok {
		next.view = b.value(x.X).view
		return b.fact(next)
	}
	return b.fact(b.typed(next, ins.(ssa.Value).Type()))
}

// follows reports whether the scan looks at what an instruction changes. Any
// other one that gets a value that leads to one lane can change that lane.
func (b *laneBody) follows(ins ssa.Instruction) bool {
	switch x := ins.(type) {
	case *ssa.Store:
		return true
	case ssa.CallInstruction:
		if fn, ok := x.Common().Value.(*ssa.Builtin); ok {
			return fn.Name() == "append" || fn.Name() == "copy" // see visitBulk
		}
		fn, _ := b.callee(x.Common())
		return fn != nil && len(fn.Blocks) > 0 && intrinsicOf(fn) == nil
	}
	return false
}

// breaks reports whether an instruction can panic for one position and not for
// another. fails tells that visit found that it can end the run. A function that
// it calls has instructions of its own, and a message may show anything.
func (b *laneBody) breaks(ins ssa.Instruction, fails bool) bool {
	placed := func(v ssa.Value) bool { return b.value(v).fixed || b.named(b.value(v)) }
	// unknown reports whether a pointer can be nil for one position. Not if
	// setup fixed it, or if the word that holds it does not depend on one.
	unknown := func(ptr ssa.Value) bool {
		switch ptr := ptr.(type) {
		case *ssa.FieldAddr, *ssa.IndexAddr:
			return false
		case *ssa.UnOp:
			if from := b.value(ptr.X); ptr.Op == token.MUL && from.vals == nil && !from.fixed {
				return false
			}
		}
		return b.value(ptr).fixed && b.value(ptr).vals == nil
	}
	switch x := ins.(type) {
	case *ssa.IndexAddr:
		if b.named(b.value(x.Index)) {
			_, n := b.elements(x.X)
			return !b.value(x.X).null && (n == nil || slices.Min(n) < int64(b.indexed.n))
		}
		return unknown(x.X) || b.value(x.Index).fixed
	case *ssa.FieldAddr:
		return unknown(x.X)
	case *ssa.Store:
		return unknown(x.Addr)
	case *ssa.UnOp:
		return x.Op == token.MUL && unknown(x.X)
	case *ssa.Panic:
		return false
	case ssa.CallInstruction:
		fn, _ := b.callee(x.Common())
		op := intrinsicOf(fn)
		name := op.String()
		if _, builtin := x.Common().Value.(*ssa.Builtin); !builtin && (op == nil || op.has(asserts) || strings.HasPrefix(name, "fmt.") || strings.HasPrefix(name, "errors.")) {
			return false
		}
		fails = true
	}
	return fails && slices.ContainsFunc(operandsOf(ins), placed)
}

// unpacks reports whether an instruction can read a reference to a lane that
// setup left in a channel, a map or an atomic.
func (b *laneBody) unpacks(ins ssa.Instruction) bool {
	switch x := ins.(type) {
	case *ssa.UnOp:
		if x.Op != token.ARROW {
			return false
		}
	case *ssa.Select, *ssa.Lookup, *ssa.Next:
	case *ssa.Call:
		fn, _ := b.callee(&x.Call)
		if name := intrinsicOf(fn).String(); name != "" && b.compares(name, x) {
			return true
		} else if fn != nil && len(fn.Blocks) > 0 && name == "" || name == "fmt.Errorf" || name != "" && b.pure(name) {
			return false
		}
	default:
		return false
	}
	// The type of the word need not be that of the result.
	refers := func(t types.Type) bool { return len(b.traceLayout(t).cells) > 0 }
	if tuple, ok := ins.(ssa.Value).Type().(*types.Tuple); ok {
		return slices.ContainsFunc(slices.Collect(tuple.Variables()), func(v *types.Var) bool { return refers(v.Type()) })
	}
	return refers(ins.(ssa.Value).Type())
}

// compares reports whether a modeled call can compare a reference to a lane that
// setup left behind, so that a result without a reference tells which lane it is.
func (b *laneBody) compares(name string, x *ssa.Call) bool {
	for _, prefix := range []string{"bits.", "close", "context.", "contract.", "fmt.", "runtime.", "schedtest.", "slices.", "strconv.", "sync.", "syscall.", "testing.", "time.", "trace."} {
		if strings.HasPrefix(name, prefix) {
			return false // no comparison, or one of its arguments alone
		}
	}
	if !strings.HasPrefix(name, "atomic.") {
		return stringFunctions[name] == nil && b.hiddenErrors
	}
	if !strings.Contains(name, "CompareAndSwap") {
		return false // it returns what it read, if anything
	}
	addr := x.Call.Args[0]
	elem := addr.Type().Underlying().(*types.Pointer).Elem()
	f := b.value(addr)
	if len(b.traceLayout(elem).cells) == 0 || f.null || f.object != nil || b.path(addr) != nil {
		return false
	}
	return f.vals == nil || slices.ContainsFunc(f.vals, func(at int64) bool {
		for i := at; i < at+width(elem); i++ {
			if b.initial[i].lanes != 0 {
				return true
			}
		}
		return false
	})
}

// ownPointer reports whether x points to the worker's own lane or to the other
// one of two.
func (b *laneBody) ownPointer(x ssa.Value) bool {
	f := b.value(x)
	_, ok := x.Type().Underlying().(*types.Pointer)
	return f.own || ok && b.members != nil && f.vals != nil && b.names(f.vals[0], 1) != 0 && !b.placed(x)
}

// keyed refuses a map that is keyed by pointers to lanes, which can hold
// something different for each of them.
func (b *laneBody) keyed(ins ssa.Instruction, m *types.Map, key ssa.Value) {
	if b.ownPointer(key) {
		b.refuse(ins, "the actor's lane is the key of a map, which can tell the workers apart")
	} else if b.identifies(m.Key()) {
		b.visits(position(ins))
	}
}

// identifies reports whether a value of type t can be a reference to a lane, or
// to a part or an object of it.
func (c *laneScan) identifies(t types.Type) bool {
	return c.refersToLanes(t) || slices.ContainsFunc(c.traceLayout(t).cells, func(r rootCell) bool {
		if ptr, ok := r.typ.Underlying().(*types.Pointer); ok {
			a, array := ptr.Elem().Underlying().(*types.Array)
			return c.laneParts[c.canonical(ptr.Elem())] || array && c.isLane(a.Elem())
		}
		return c.laneObjects || types.IsInterface(r.typ)
	})
}

// visitIndex reports whether an index selects a lane by its position.
func (b *laneBody) visitIndex(x *ssa.IndexAddr, f *laneFact) bool {
	coll, index := b.value(x.X), b.value(x.Index)
	fixed := coll.fixed || index.fixed
	if index.index || coll.null || coll.object != nil || f.vals != nil {
		return fixed || b.named(index)
	}
	elem := x.Type().Underlying().(*types.Pointer).Elem()
	size := width(elem)
	base, n := b.elements(x.X)
	// An array in the lane that a loop selects is part of the lane.
	lanes := base == nil && b.leadsToLanes(elem) && b.path(x.X) == nil
	for i := range base {
		set := b.leads(base[i], n[i]*size)
		lanes = lanes || set != 0 && (b.members == nil || set != 1<<b.members[i])
	}
	if !lanes {
		return fixed || b.named(index)
	}
	b.reads = b.reads || !b.quiet
	if base != nil && b.table(base, n, size) {
		if l := b.counting(x.Index, x.Block()); l != nil {
			b.loops[l.laneNest] = true
			return fixed
		}
		if index.choice != 0 {
			if !b.quiet && !b.choices[index.choice] {
				b.choices[index.choice], b.grew = true, true
			}
			return fixed
		}
	}
	return true
}

// visitLoad reports whether a read depends on the position of a lane.
func (b *laneBody) visitLoad(x *ssa.UnOp, f *laneFact) bool {
	ptr := b.value(x.X)
	n := width(x.Type())
	switch {
	case ptr.null:
		return false // it panics
	case b.readsFixed(ptr.vals, n):
		b.reads = b.reads || !b.quiet
		return true
	case ptr.object != nil || ptr.fixed:
	case ptr.vals != nil:
		if b.fixedWords(ptr.vals, n) && !b.changes(x, ptr.vals) {
			break // setup fixed the value
		}
		for at := range n {
			of := func(i int) laneSet { return b.initial[ptr.vals[i]+at].lanes }
			if !b.alike(ptr.vals, of) || of(0) == b.indexed.all {
				return true
			}
		}
	case b.path(x.X) == nil:
		if b.hides(x.Type()) || b.arrays(x.Type(), b.isLane) {
			return true // possibly a word that setup filled, or all lanes
		}
	}
	return ptr.fixed || f.fixed
}

func (b *laneBody) visitBinOp(x *ssa.BinOp) bool {
	l, r := b.value(x.X), b.value(x.Y)
	fixed := b.holds(l) || b.holds(r)
	if !comparison(x.Op) {
		return fixed && !b.sumsAll(x) || b.named(l) || b.named(r)
	}
	if b.named(l) || b.named(r) {
		// Two choices are the same lane or not in every order.
		return !b.named(l) || !b.named(r) || x.Op != token.EQL && x.Op != token.NEQ
	}
	if _, ptr := x.X.Type().Underlying().(*types.Pointer); !ptr && !l.null && !r.null && b.refersToLanes(x.X.Type()) {
		return true // the pointers inside tell the lanes apart
	}
	return fixed || b.tells(l) && !r.null || b.tells(r) && !l.null
}

// sumsAll reports whether x sums up the same word of every lane, read in one
// step.
func (b *laneBody) sumsAll(x *ssa.BinOp) bool {
	if !commutes(x.Op) || !hasInfo(x.Type(), types.IsInteger) {
		return false
	}
	var set laneSet
	var word int64
	instrs := x.Block().Instrs
	first := len(instrs)
	var walk func(v ssa.Value) bool
	walk = func(v ssa.Value) bool {
		if sum, ok := v.(*ssa.BinOp); ok && sum.Op == x.Op {
			return walk(sum.X) && walk(sum.Y)
		}
		load, ok := v.(*ssa.UnOp)
		if !ok || load.Op != token.MUL || load.Block() != x.Block() || !same(b.value(load.X).vals) {
			return false
		}
		lane, at := b.indexed.column(b.value(load.X).vals[0])
		if lane < 0 || set>>lane&1 != 0 || set != 0 && at != word {
			return false
		}
		first = min(first, slices.Index(instrs, ssa.Instruction(load)))
		set, word = set|1<<lane, at
		return true
	}
	return walk(x) && set == b.indexed.all && !slices.ContainsFunc(instrs[first:slices.Index(instrs, ssa.Instruction(x))], writes)
}

// commutes reports whether op combines integers in any order.
func commutes(op token.Token) bool {
	switch op {
	case token.ADD, token.MUL, token.AND, token.OR, token.XOR:
		return true
	}
	return false
}

// writes reports whether an instruction can change memory.
func writes(ins ssa.Instruction) bool {
	switch ins.(type) {
	case *ssa.Store, *ssa.MapUpdate, ssa.CallInstruction, *ssa.Send, *ssa.Select, *ssa.RunDefers:
		return true
	}
	return false
}

// visitStore records what a store leaves behind and reports whether it does more
// than set a variable of this call.
func (b *laneBody) visitStore(x *ssa.Store) bool {
	ptr := b.value(x.Addr)
	if o := ptr.object; o != nil && !o.escaped {
		return o.owner != b.key
	}
	if _, constant := x.Val.(*ssa.Const); ptr.fixed || b.placed(x.Addr) || !constant && b.covers(x.Addr) {
		b.visits(position(x))
	}
	return true
}

// covers reports whether x points to several lanes at once. A write to all of
// them has to leave the same in each.
func (b *laneBody) covers(x ssa.Value) bool {
	t := x.Type().Underlying().(*types.Pointer).Elem()
	if vals := b.value(x).vals; vals != nil {
		return b.several(vals, width(t))
	}
	return b.path(x) == nil && b.arrays(t, b.isLane)
}

// several reports whether n words at one of some setup addresses lie in more
// than one lane.
func (c *laneScan) several(vals []int64, n int64) bool {
	return slices.ContainsFunc(vals, func(at int64) bool { set := c.names(at, n); return set&(set-1) != 0 })
}

// visitBulk reports whether copy, append or clear can change a lane because of
// its position.
func (b *laneBody) visitBulk(name string, dst ssa.Value) bool {
	f := b.value(dst)
	elem := dst.Type().Underlying().(*types.Slice).Elem()
	switch {
	case f.null || f.object != nil || name == "append" && f.vals != nil && !slices.ContainsFunc(f.vals, func(id int64) bool { return b.values[id][2] > 0 }):
		return false
	case f.fixed:
		return true
	case f.vals == nil:
		return b.isLane(elem)
	}
	for i, id := range f.vals {
		n := b.values[id][1]
		if name == "append" {
			n = b.values[id][2]
		}
		set := b.names(b.values[id][0], n*width(elem))
		if name == "clear" && set == b.indexed.all {
			continue
		}
		if set&(set-1) != 0 || set != 0 && (b.members == nil || set != 1<<b.members[i]) {
			return true
		}
	}
	return false
}

// pure reports whether a modeled call only computes a value from its arguments
// and keeps none of them.
func (c *laneScan) pure(name string) bool {
	switch name {
	case "fmt.Sprint", "errors.New", "slices.Contains":
		return true
	case "fmt.Sprintf", "fmt.Sprintln", "errors.Is":
		// They run the methods of the errors that the program defines.
		return !slices.ContainsFunc(c.tables, func(d dispatch) bool { return types.Implements(d.typ, errorType.Underlying().(*types.Interface)) })
	}
	for _, prefix := range []string{"bits.", "strconv.", "time.Time.", "time.Duration."} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return stringFunctions[name] != nil
}

// visitCall reports whether the result of a call depends on the position of a
// lane, whether the call changes anything, and whether it can panic.
func (b *laneBody) visitCall(x ssa.CallInstruction, returned bool, f *laneFact) (fixed, acts, fails bool) {
	com := x.Common()
	args := operandsOf(x)
	all := slices.ContainsFunc(args, func(v ssa.Value) bool { return b.tells(b.value(v)) })
	if _, ok := x.(*ssa.Call); !ok {
		if all {
			b.visits(position(x)) // the call runs later
		}
		return false, true, true
	}
	if fn, ok := com.Value.(*ssa.Builtin); ok {
		switch fn.Name() {
		case "recover":
			if !b.quiet {
				b.recovers = position(x)
			}
			return false, true, false
		case "len", "cap", "min", "max":
			return f.fixed, false, false
		case "append", "copy":
			content := b.copied(x, com.Args[1])
			if b.visitBulk(fn.Name(), com.Args[0]) {
				b.visits(position(x))
			}
			return all || b.holds(content), true, true
		case "clear":
			if _, ok := com.Args[0].Type().Underlying().(*types.Slice); ok && b.visitBulk("clear", com.Args[0]) {
				b.visits(position(x))
			}
		case "delete":
			b.keyed(x, com.Args[0].Type().Underlying().(*types.Map), com.Args[1])
			if all {
				b.visits(position(x))
			}
		}
		return all, true, true
	}
	fn, _ := b.callee(com)
	op := intrinsicOf(fn)
	switch name := op.String(); {
	case name == "schedtest.Actor.Choose", name == "schedtest.Actor.ChooseNamed":
		n := b.value(com.Args[2]).vals
		if name != "schedtest.Actor.Choose" {
			_, n = b.elements(com.Args[2])
		}
		if same(n) && n[0] == int64(b.indexed.n) {
			f.choice = b.choiceID(fmt.Sprintf("%p %s", b.fn, x.(*ssa.Call).Name()))
		}
		return false, true, false
	case name == "schedtest.Actor.Index":
		// The number of an unknown actor names a lane like the actor does.
		return b.value(com.Args[0]).vals == nil, false, false
	case op.has(asserts):
		return false, false, true
	case (name == "errors.As" || name == "libmodel.assignError") && len(b.hiddenTypes) > 0:
		b.visits(position(x)) // it can fill a variable with a reference that setup left in an error
		return true, true, true
	case name != "" && !b.unordered(name) && slices.ContainsFunc(com.Args, func(v ssa.Value) bool { return b.ordered(b.value(v)) }):
		if !b.pure(name) {
			b.visits(position(x))
		}
		return true, !b.pure(name), true
	case b.pure(name):
		return all, false, b.panics(x)
	case name != "" || fn == nil || len(fn.Blocks) == 0:
		return all, true, true
	}
	return returned, b.acting[x], b.failing[x] || b.value(com.Value).maybe
}

// unordered reports whether the result and the effect of a modeled operation do
// not depend on the order of what its arguments lead to. An atomic only keeps a
// reference. A comparison that panics can depend on what comes before it.
func (c *laneScan) unordered(name string) bool {
	return name == "slices.Contains" && c.comparable(anything) || strings.HasPrefix(name, "atomic.")
}

// anything is the type any.
var anything = types.NewInterfaceType(nil, nil)

// comparable reports whether no comparison of two values of type t can panic,
// since the program puts nothing in an interface there that Go cannot compare.
func (c *laneScan) comparable(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Interface:
		if !slices.ContainsFunc(c.tables, func(d dispatch) bool { return !types.Comparable(d.typ) }) {
			return true
		}
		return !slices.ContainsFunc(c.tables, func(d dispatch) bool {
			_, record := d.typ.Underlying().(*types.Struct)
			_, array := d.typ.Underlying().(*types.Array)
			// A struct or an array can hold an interface again.
			return types.Implements(d.typ, u) && (record || array || !types.Comparable(d.typ))
		})
	case *types.Struct:
		for field := range u.Fields() {
			if !c.comparable(field.Type()) {
				return false
			}
		}
	case *types.Array:
		return c.comparable(u.Elem())
	}
	return true
}

// panics reports whether an instruction can panic. It lists those that cannot. A
// call of a function in the program has instructions of its own.
func (b *laneBody) panics(ins ssa.Instruction) bool {
	// all reports whether every actor has a number that is fine.
	all := func(x ssa.Value, fine func(n int64) bool) bool {
		vals := b.value(x).vals
		return vals != nil && !slices.ContainsFunc(vals, func(n int64) bool { return !fine(n) })
	}
	// valid reports whether a pointer is not nil.
	valid := func(ptr ssa.Value) bool {
		switch ptr.(type) {
		case *ssa.Alloc, *ssa.FieldAddr, *ssa.FreeVar, *ssa.Global, *ssa.IndexAddr:
			return true
		}
		f := b.value(ptr)
		return b.path(ptr) != nil || !f.null && !f.maybe && (f.object != nil || f.vals != nil && !slices.Contains(f.vals, 0))
	}
	switch x := ins.(type) {
	case *ssa.Alloc, *ssa.ChangeInterface, *ssa.ChangeType, *ssa.Convert, *ssa.DebugRef, *ssa.Extract, *ssa.Field, *ssa.If, *ssa.Jump,
		*ssa.MakeClosure, *ssa.MakeInterface, *ssa.MakeMap, *ssa.Next, *ssa.Phi, *ssa.Range, *ssa.Return:
		return false
	case *ssa.FieldAddr:
		return !valid(x.X)
	case *ssa.Store:
		return !valid(x.Addr)
	case *ssa.UnOp:
		return x.Op == token.ARROW || x.Op == token.MUL && !valid(x.X)
	case *ssa.IndexAddr:
		if b.path(x) != nil {
			return false // a loop selects a lane
		}
		if a, ok := x.X.Type().Underlying().(*types.Pointer); ok {
			n := a.Elem().Underlying().(*types.Array).Len()
			return !valid(x.X) || !all(x.Index, func(i int64) bool { return i >= 0 && i < n }) && !ranges(x)
		}
		_, n := b.elements(x.X)
		return (len(n) == 0 || !all(x.Index, func(i int64) bool { return i >= 0 && i < slices.Min(n) })) && !ranges(x)
	case *ssa.BinOp:
		switch x.Op {
		case token.QUO, token.REM:
			return !all(x.Y, func(n int64) bool { return n != 0 })
		case token.SHL, token.SHR:
			return !hasInfo(x.Y.Type(), types.IsUnsigned) && !all(x.Y, func(n int64) bool { return n >= 0 })
		case token.EQL, token.NEQ:
			return !b.value(x.X).null && !b.value(x.Y).null && !b.comparable(x.X.Type())
		}
		return false
	case *ssa.Lookup:
		m, ok := x.X.Type().Underlying().(*types.Map)
		return !ok || !b.comparable(m.Key())
	case *ssa.MakeChan:
		return !all(x.Size, func(n int64) bool { return n >= 0 })
	case *ssa.TypeAssert:
		return !x.CommaOk
	case *ssa.Call:
		if fn, ok := x.Call.Value.(*ssa.Builtin); ok {
			switch fn.Name() {
			case "len", "cap", "min", "max", "recover":
				return false
			}
			return true
		}
		fn, _ := b.callee(&x.Call)
		name := intrinsicOf(fn).String()
		if name == "slices.Contains" || name == "errors.Is" {
			return !b.comparable(anything)
		}
		return !b.pure(name) || !total(name)
	}
	return true
}

// ranges reports whether x selects an element with the counter of a loop that
// ends at the length of the same slice or array.
func ranges(x *ssa.IndexAddr) bool {
	next, ok := x.Index.(*ssa.BinOp)
	if !ok || next.Op != token.ADD || !next.Block().Dominates(x.Block()) {
		return false
	}
	counter, _ := next.X.(*ssa.Phi)
	if counter == nil || !slices.ContainsFunc(counter.Edges, func(v ssa.Value) bool { return isNumber(v, -1) }) || !isNumber(next.Y, 1) ||
		slices.ContainsFunc(counter.Edges, func(v ssa.Value) bool { return !isNumber(v, -1) && v != next }) {
		return false
	}
	end, _ := next.Block().Instrs[len(next.Block().Instrs)-1].(*ssa.If)
	if end == nil || len(next.Block().Succs) != 2 || !next.Block().Succs[0].Dominates(x.Block()) {
		return false
	}
	cond, _ := end.Cond.(*ssa.BinOp)
	if cond == nil || cond.Op != token.LSS || cond.X != next {
		return false
	}
	if ptr, ok := x.X.Type().Underlying().(*types.Pointer); ok {
		return isNumber(cond.Y, ptr.Elem().Underlying().(*types.Array).Len())
	}
	size, _ := cond.Y.(*ssa.Call)
	if size == nil {
		return false
	}
	fn, _ := size.Call.Value.(*ssa.Builtin)
	return fn != nil && fn.Name() == "len" && size.Call.Args[0] == x.X
}

// isNumber reports whether v is a constant with the value n.
func isNumber(v ssa.Value, n int64) bool {
	x, ok := v.(*ssa.Const)
	return ok && x.Value != nil && x.Value.Kind() == constant.Int && x.Int64() == n
}

// total reports whether a modeled call that only computes a value does so for all
// arguments. TestTotal checks the names with tables.
func total(name string) bool {
	switch name {
	case "strings.Repeat", "strings.Replace", "strings.ReplaceAll", "strings.Join":
		return false // a negative count, or a result that is too long
	case "errors.New", "fmt.Sprint", "fmt.Sprintf", "fmt.Sprintln", "strconv.Itoa", "strconv.FormatBool":
		return true
	}
	if op, ok := strings.CutPrefix(name, "bits."); ok {
		return !strings.HasPrefix(op, "Div") && !strings.HasPrefix(op, "Rem")
	}
	return strings.HasPrefix(name, "time.Time.") || strings.HasPrefix(name, "time.Duration.") || stringFunctions[name] != nil
}

func (c *laneScan) choiceID(key string) int {
	id, ok := c.choiceIDs[key]
	if !ok {
		id = len(c.choices)
		c.choiceIDs[key] = id
		c.choices = append(c.choices, false)
	}
	return id
}

// finish checks what is still in use at the scheduling points of the body.
func (b *laneBody) finish() {
	for _, ins := range b.f.code {
		b.acts = b.acts || b.acting[ins]
		b.fails = b.fails || b.failing[ins]
	}
	if b.quiet {
		return
	}
	for v, i := range b.f.slots {
		if f := b.env[v]; f != nil {
			b.assign(b.indexed.roles, b.fn, i, v.Type(), f, b.loose)
			if b.loose {
				b.holdIndex(f)
			}
		}
	}
	for _, nest := range b.code(b.fn).loops {
		if b.loops[nest] {
			if bad := b.counts(nest).check(); bad != nil {
				b.visits(position(bad))
			}
		}
	}
	for _, pc := range b.stops {
		ins := b.f.code[pc]
		bad := false
		for v, i := range b.f.slots {
			bad = bad || b.env[v] != nil && b.f.live[pc][i/64]>>(i%64)&1 != 0 && b.holds(b.env[v])
		}
		if bad {
			b.visits(position(ins))
		}
	}
}

// suspends reports whether an actor can take a step at an instruction, apart
// from the steps of a function that it calls. op is the operation that a call
// runs, if the model runs it itself. An operation takes a step unless it is
// known to compute something from its arguments alone.
func (c *laneScan) suspends(ins ssa.Instruction, op *intrinsic) bool {
	if channelOp(ins) {
		return true
	}
	if c.sharedMemory {
		switch x := ins.(type) {
		case *ssa.Store:
			return true
		case *ssa.UnOp:
			return x.Op == token.MUL
		}
		if readsMemory(ins, op != nil) {
			return true
		}
	}
	_, spawns := ins.(*ssa.Go)
	return spawns || op != nil && !c.pure(op.name) && !op.has(asserts) && !op.is("schedtest.Actor.Index")
}
