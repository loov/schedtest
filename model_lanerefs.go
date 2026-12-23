package schedtest

import (
	"go/types"
	"reflect"
	"slices"

	"golang.org/x/tools/go/ssa"

	"github.com/loov/schedtest/internal/symcheck"
)

// Symmetry sorts the lanes, so two states share a key if some permutation of
// the lanes turns one into the other. Only the slots and the actors move.
// Everything else in the key keeps its place: shared memory, dynamic
// objects, timers and the other actors.
//
// Lanes i and j may trade places only if that rest stays the same when i and
// j trade names. So a lane that the rest names is pinned: its key includes
// its position, and only the other lanes trade places. That covers a
// reference to its slot, to its actor or to setup data of its own, wherever
// it is held. Pinning a lane never merges too much, it only saves less.
//
// Setup data stays in place as well. The key of a lane includes the words of
// its own data that changed, and lanes whose data had another shape after
// setup never trade places. A setup word that still has its value names no
// lane. A table of pointers built in setup names the lanes by position, like
// the declared slices do, and the scenario promises to treat every position
// alike. An actor that holds such a pointer names its lane all the same, and
// laneScan finds code that keeps what it read through one over a step.

// laneSet holds one bit for each lane.
type laneSet uint64

// laneRefs records what setup data belongs to which lanes.
type laneRefs struct {
	all laneSet
	// names gives the lanes that a reference to a setup word names. The
	// word is in their slot, only they reach it, or it leads to their slot.
	names []laneSet
	// own lists by lane the setup words that some but not all lanes reach.
	// Equal positions correspond between lanes with the same shape.
	own [][]laneWord
	// place gives the position in own of each word that one lane reaches.
	place map[int64]int64
	// timers lists by lane the setup timers that name it.
	timers [][]laneTimer
	// shapes identifies the setup data of each lane apart from the lane's
	// position.
	shapes []int64
	// tied lists the other words that belong to lanes. No key compares
	// them, so a change pins these lanes.
	tied        []laneWord
	cells       []laneCell
	slots       [][]laneCell // by lane, with addresses relative to its columns
	setupTimers []timer
	// ownIndex marks the registers of each function that hold the index of the
	// actor in all calls. roles tells which registers hold a number that names
	// a lane, and captured does so for what a closure captured, by position.
	// scan is the position of code that visits the lanes over several steps.
	ownIndex map[*ssa.Function]map[int]bool
	roles    map[*ssa.Function]map[int]*laneRole
	captured map[*ssa.Function]map[int]*laneRole
	scan     string
	// scratch lists the Scratch slices, and scratchOwn tells which worker uses
	// a word in them as its own.
	scratch    []object
	scratchOwn map[int64]laneSet
	// loaded tells that the lanes that an actor names depend on memory, and
	// not on its own state alone.
	loaded bool
	// renamings, partners and partnerAt belong to laneChecker. See
	// findPartners.
	renamings map[string]*renaming
	partners  [][]laneWord // by lane
	partnerAt map[int64]partnerWord
	// pins and actors cache the lanes that a shared part and an actor
	// outside the group name.
	pins   map[int64]laneSet
	actors map[laneActor]laneSet
}

// laneActor is the state of one actor outside the group.
type laneActor struct {
	id int
	actorKey
}

// laneWord is a setup word and its value after setup.
type laneWord struct {
	rootCell // without a type if the word holds no reference
	initial  int64
}

// partnerWord is a position in laneRefs.partners.
type partnerWord struct{ lane, index int }

// laneCell is a setup word that can hold a reference.
type laneCell struct {
	rootCell
	initial int64
	lanes   laneSet // that the initial value names
}

// laneRole tells where the numbers in a register or a captured value come from.
// The number alone does not show whether it is an index or a choice.
type laneRole struct {
	choice bool // the number of a choice that selects a lane
	// words lists the indices that code gets there which another actor can
	// run than the worker they belong to. If unknown is set, the scan does not
	// know which words those are.
	words   []indexWord
	unknown bool
	// numbers lists every number that a worker computed from its index and
	// that the value leads to, whoever runs the code. Only laneChecker uses
	// it, to rename them.
	numbers []indexNumber
}

// indexNumber is a number that a worker computed from its index.
type indexNumber struct {
	path  []indexStep       // from the value to the number
	lanes map[int64]laneSet // by number
}

type indexStep struct {
	in indexPlace
	at int64
}

// indexWord is a word with a number that a worker computed from its index.
type indexWord struct {
	in    indexPlace
	at    int64             // offset
	lanes map[int64]laneSet // by the number in the word
}

// indexPlace tells where an indexWord is.
type indexPlace int

const (
	inValue  indexPlace = iota // it is the value itself
	inStruct                   // the value is a struct with several words
	behind                     // the value is a pointer
)

// lanes returns the lanes that x names by the numbers in it.
func (r *laneRole) lanes(s *image, id int, x int64) laneSet {
	if r.unknown {
		return s.indexed.all
	}
	var pins laneSet
	for _, w := range r.words {
		n := x
		switch {
		case w.in != inValue && x <= 0:
			continue // no struct or pointer yet
		case w.in == inStruct:
			n = s.values[x][w.at]
		case w.in == behind && x >= stackBase:
			// Stack words belong to this continuation, even on a flat walk.
			at := x - stackBase + w.at
			if id < 0 || at < 0 || at >= int64(len(s.actors[id].stack)) {
				return s.indexed.all
			}
			n = s.actors[id].stack[at]
		case w.in == behind:
			n = s.load(x + w.at)
			if x+w.at >= s.fixedEnd { // setup words with an index never change
				s.indexed.loaded = true
			}
		}
		if set, ok := w.lanes[n]; ok {
			pins |= set
		} else {
			pins = s.indexed.all
		}
	}
	return pins
}

type laneTimer struct {
	index       int
	due, period int64
}

// ownRef marks a reference to the lane's own slot, index or actor in a key. It
// lies above every address and actor handle.
const ownRef = 1 << 52

// named returns the lanes that the size words at addr name apart from lane
// index, or from no lane if index is negative. A reference to words of every
// lane is a table and names none.
func (l *lanes) named(index int, addr, size int64) laneSet {
	if addr > actorRef {
		if i := addr - actorRef - 1 - int64(l.first); i >= 0 && i < int64(l.n) && int(i) != index {
			return 1 << i
		}
		return 0
	}
	if addr <= 0 {
		return 0
	}
	for _, r := range l.scratch {
		// A step clears the words, but their addresses still differ.
		if addr >= r.base+r.size || addr+size <= r.base || addr <= r.base && addr+size >= r.base+r.size {
			continue
		}
		var set laneSet
		for at := addr; at < addr+size; at++ {
			if set |= l.scratchOwn[at]; l.scratchOwn[at] == 0 {
				return l.all
			}
		}
		return set &^ l.lane(index)
	}
	var all, other laneSet
	for _, set := range l.names[min(addr, int64(len(l.names))):min(addr+size, int64(len(l.names)))] {
		all |= set
		if index < 0 || set>>index&1 == 0 {
			other |= set
		}
	}
	if all == l.all {
		return 0
	}
	return other
}

// local maps a reference to a lane's own slot, index or actor to the same
// value for every lane. It returns zero for any other reference.
func (l *lanes) local(addr, size int64, index int) int64 {
	switch {
	case index < 0 || addr <= 0:
	case addr > actorRef:
		if addr == actorRef+1+int64(l.first+index) {
			return ownRef
		}
	case addr < int64(len(l.names)) && l.names[addr] == 1<<index && l.place[addr] != 0:
		return 2*ownRef + l.place[addr]
	case addr == l.captures[index]:
		return ownRef + addr - l.captures[index] + l.captures[0]
	default:
		for _, c := range l.columns {
			if start := c.base + int64(index)*c.size; addr >= start && addr+size <= start+c.size {
				return ownRef + addr - int64(index)*c.size
			}
		}
	}
	return 0
}

// naming returns a collector that adds the lanes that references name to pins.
// For an actor of the group it also renames references to its own lane. The
// shared part of a state has ID -1.
func (s *image) naming(id int, pins *laneSet) *collector {
	l := s.indexed
	index := id - l.first
	if index >= l.n {
		index = -1
	}
	g := s.visiting(func(addr, size int64) int64 {
		if to := l.local(addr, size, index); to != 0 {
			return to
		}
		*pins |= l.named(index, addr, size)
		return addr
	})
	if len(l.captured) > 0 {
		// A closure can name a lane by a number that it captured.
		g.found = func(closure int64) {
			data := s.values[closure]
			if data[0] < 0 {
				return
			}
			for j, role := range l.captured[s.list[data[0]].fn] {
				*pins |= role.lanes(s, id, data[1+j]) &^ l.lane(index)
			}
		}
	}
	return g
}

// lane returns the set of one lane, or none for an actor outside the group.
func (l *lanes) lane(index int) laneSet {
	if index < 0 || index >= l.n {
		return 0
	}
	return 1 << index
}

// actorRefs renames the references of a suspended actor and returns the lanes
// it names.
func (s *image) actorRefs(id int, t *thread) laneSet {
	l := s.indexed
	index := id - l.first
	var pins laneSet
	own := l.lane(index)
	for _, f := range t.frames {
		if symcheck.Fault == symcheck.Index {
			break
		}
		roles := l.roles[f.fn]
		for _, i := range f.keep[f.pc].slots {
			x := f.regs[i]
			role := roles[i]
			if role != nil {
				pins |= role.lanes(s, id, x) &^ own
				if role.choice && (own == 0 || x != int64(index)) {
					pins = l.all
				}
			}
			// A choice counts from zero, whatever its type.
			if (role == nil || !role.choice) && l.id != nil && types.Identical(f.types[i], l.id) {
				if x -= l.idBase; own != 0 {
					if x == int64(index) && l.ownIndex[f.fn][i] {
						f.regs[i] = 0
						continue
					}
					// Keep another lane's index apart from the lane's own.
					if f.regs[i] >= 0 {
						f.regs[i]++
					}
				}
				if x >= 0 && x < int64(l.n) {
					pins |= 1 << x
				}
			}
		}
	}
	g := s.naming(id, &pins)
	g.waits(t)
	g.continuation(t)
	return pins
}

// slotRefs renames the references in a lane's slot, given its column words, and
// returns the other lanes they name. A link that setup stored keeps its
// address, and the shapes of the lanes cover it.
func (s *image) slotRefs(index int, words []int64) laneSet {
	l := s.indexed
	var pins laneSet
	var g *collector
	for _, c := range l.slots[index] {
		if x := words[c.addr]; x != 0 && (x != c.initial || c.lanes == 0) {
			if g == nil {
				g = s.naming(l.first+index, &pins)
			}
			words[c.addr] = g.word(c.kind, c.typ, x)
		}
	}
	return pins
}

// sharedPins returns the lanes that the shared part of a state names. id
// identifies that part.
func (s *image) sharedPins(id int64) laneSet {
	l := s.indexed
	if pins, ok := l.pins[id]; ok {
		return pins
	}
	var pins laneSet
	for i := range s.actors {
		if i >= l.first && i < l.first+l.n || len(s.actors[i].frames) == 0 {
			continue
		}
		key := laneActor{i, s.actors[i].key()}
		set, ok := l.actors[key]
		if !ok {
			t := s.actors[i].clone()
			l.loaded = false
			set = s.actorRefs(i, &t)
			if !l.loaded {
				l.actors[key] = set
				s.retained += int64(reflect.TypeFor[laneActor]().Size()) + 8
			}
		}
		pins |= set
	}
	g := s.naming(-1, &pins)
	for i, tm := range s.timers {
		if i >= len(l.setupTimers) {
			g.closure(tm.callback)
			g.address(tm.handle)
			g.address(tm.ctx)
		}
	}
	for _, w := range l.tied {
		if s.load(w.addr) != w.initial {
			pins |= l.names[w.addr]
		}
	}
	for _, c := range l.cells {
		x := s.load(c.addr)
		if x == c.initial || symcheck.Fault == symcheck.Ref {
			continue
		}
		if b, ok := c.typ.(*backing); ok && b.kind == mapStorage {
			s.mapRefs(b, c.initial, x, g)
			continue
		}
		pins |= c.lanes
		g.word(c.kind, c.typ, x)
	}
	for _, obj := range s.objects[s.fixed:] {
		if b, ok := obj.elem.(*backing); ok {
			b.cells(obj.size, func(j int64, t types.Type) {
				// The list of all contexts is not part of the program.
				if b.kind != contextStorage || j != ctxNext {
					g.word(g.wordKind(t), t, s.load(obj.base+j))
				}
			})
		} else if layout := g.traceLayout(obj.elem); len(layout.cells) > 0 {
			for at := obj.base; at < obj.base+obj.size; at += layout.stride {
				for _, c := range layout.cells {
					g.word(c.kind, c.typ, s.load(at+c.addr))
				}
			}
		}
	}
	l.pins[id] = pins
	s.retained += 16
	return pins
}

// mapRefs visits the entries that a setup map gained or lost.
func (s *image) mapRefs(b *backing, before, after int64, g *collector) {
	old, now := s.values[before], s.values[after]
	visit := func(entries, other []int64) {
		known := map[[2]int64]bool{}
		for i := 0; i < len(other); i += 2 {
			known[[2]int64{other[i], other[i+1]}] = true
		}
		for i := 0; i < len(entries); i += 2 {
			if key, value := entries[i], entries[i+1]; !known[[2]int64{key, value}] {
				if b.key != nil {
					g.word(g.wordKind(b.key), b.key, key)
				}
				g.value(b.elem, value)
			}
		}
	}
	visit(now, old)
	visit(old, now)
}

// ownKey appends the setup data of a lane that changed and adds the other lanes
// it names to pins.
func (s *image) ownKey(index int, key []int64, pins *laneSet) []int64 {
	l := s.indexed
	for k, w := range l.own[index] {
		if x := s.load(w.addr); x != w.initial {
			if w.typ != nil {
				x = s.naming(l.first+index, pins).word(w.kind, w.typ, x)
			}
			key = append(key, int64(k), x)
		}
	}
	for k, tm := range l.timers[index] {
		if x := s.timers[tm.index]; x.due != tm.due || x.period != tm.period {
			key = append(key, -1-int64(k), s.pack(x.due, x.period))
		}
	}
	return key
}

// findLaneRefs decides which setup data belongs to which lanes. It runs once,
// on the initial state.
func (s *image) findLaneRefs() string {
	l := s.indexed
	l.laneRefs = laneRefs{
		all: 1<<l.n - 1, names: make([]laneSet, s.fixedEnd), own: make([][]laneWord, l.n),
		timers: make([][]laneTimer, l.n), shapes: make([]int64, l.n), slots: make([][]laneCell, l.n),
		setupTimers: slices.Clone(s.timers), place: map[int64]int64{},
		pins: map[int64]laneSet{}, actors: map[laneActor]laneSet{},
		scratch: s.scratchRanges, scratchOwn: map[int64]laneSet{},
	}
	for _, c := range l.columns {
		for i := range l.n {
			for j := range c.size {
				l.names[c.base+int64(i)*c.size+j] = 1 << i
			}
		}
	}
	cells := map[int64]rootCell{}
	for _, r := range s.setupRoots() {
		cells[r.addr] = r
	}
	// The list of all contexts is not part of the program, and no step can
	// read what another one left in a Scratch slice.
	hidden := map[int64]bool{s.contextRoot: true}
	for _, obj := range s.objects[:s.fixed] {
		if b, ok := obj.elem.(*backing); ok && b.kind == contextStorage {
			hidden[obj.base+ctxNext] = true
		}
	}
	for addr, mark := range s.scratchWords {
		if mark != 0 {
			hidden[int64(addr)] = true
		}
	}
	for addr := range hidden {
		delete(cells, addr)
	}
	addrs := make([]int64, 0, len(cells))
	for addr := range cells {
		addrs = append(addrs, addr)
	}
	slices.Sort(addrs)
	own := s.findOwn(cells, hidden)
	l.findOwners(s, cells, addrs)
	for _, addr := range addrs {
		c := laneCell{rootCell: cells[addr], initial: s.load(addr)}
		index, offset := l.column(addr)
		s.visiting(func(to, size int64) int64 {
			c.lanes |= l.named(index, to, size)
			return to
		}).word(c.kind, c.typ, c.initial)
		if index >= 0 {
			c.addr = offset
			l.slots[index] = append(l.slots[index], c)
		} else {
			if own[addr] {
				c.lanes = 0 // the key of its lane tells whether it changed
			}
			l.cells = append(l.cells, c)
		}
	}
	for addr, set := range l.names {
		if index, _ := l.column(int64(addr)); set != 0 && index < 0 && !own[int64(addr)] && !hidden[int64(addr)] {
			l.tied = append(l.tied, laneWord{rootCell{addr: int64(addr)}, s.load(int64(addr))})
		}
	}
	reason := s.scanLanes(cells)
	if l.reslices && !l.spare {
		l.spare = true
		return s.findLaneRefs()
	}
	if symcheck.Fault == symcheck.Scan {
		l.scan = ""
	}
	s.findShapes(cells)
	return reason
}

// column returns the lane whose slot holds addr and the offset within its
// columns, or -1.
func (l *lanes) column(addr int64) (int, int64) {
	var offset int64
	for _, c := range l.columns {
		if at := addr - c.base; at >= 0 && at < int64(l.n)*c.size {
			return int(at / c.size), offset + at%c.size
		}
		offset += c.size
	}
	return -1, 0
}

// setupRefs calls visit for each setup word that the value of a cell or
// register refers to.
func (s *image) setupRefs(c rootCell, x int64, visit func(int64)) {
	s.visiting(func(addr, size int64) int64 {
		if o := s.objectAt(addr); o >= 0 && o < s.fixed {
			if _, ok := s.objects[o].elem.(*backing); ok {
				addr, size = s.objects[o].base, s.objects[o].size
			}
			for at := addr; at < min(addr+size, s.fixedEnd); at++ {
				visit(at)
			}
		}
		return addr
	}).word(c.kind, c.typ, x)
}

// findOwn follows the closures and slots of all lanes at once and records the
// words that only some lanes reach. What every lane reaches in the same number
// of steps is common, and so is everything behind it. It returns the words it
// recorded.
func (s *image) findOwn(cells map[int64]rootCell, hidden map[int64]bool) map[int64]bool {
	l := s.indexed
	type visit struct {
		addr int64
		lane int
	}
	reached := map[int64]laneSet{}
	next := make([][]int64, l.n)
	follow := func(i int, c rootCell, x int64) {
		if c.typ != nil {
			s.setupRefs(c, x, func(at int64) { next[i] = append(next[i], at) })
		}
	}
	for i := range l.n {
		if t := s.actors[l.first+i].clone(); len(t.frames) > 0 {
			f := t.frames[0]
			for j, v := range f.fn.FreeVars {
				follow(i, rootCell{0, s.wordKind(v.Type()), v.Type()}, f.regs[j])
			}
		}
		for _, c := range l.columns {
			for at := c.base + int64(i)*c.size; at < c.base+int64(i+1)*c.size; at++ {
				follow(i, cells[at], s.load(at))
			}
		}
	}
	for slices.ContainsFunc(next, func(w []int64) bool { return len(w) > 0 }) {
		round := map[int64]laneSet{}
		for i, words := range next {
			for _, at := range words {
				round[at] |= 1 << i
			}
		}
		words := next
		next = make([][]int64, l.n)
		for i := range words {
			for _, at := range words[i] {
				if index, _ := l.column(at); index >= 0 || hidden[at] || round[at] == l.all || reached[at]>>i&1 != 0 {
					continue
				}
				reached[at] |= 1 << i
				c := cells[at]
				c.addr = at
				l.own[i] = append(l.own[i], laneWord{c, s.load(at)})
				follow(i, cells[at], s.load(at))
			}
		}
	}
	own := map[int64]bool{}
	for i := range l.own {
		l.own[i] = slices.DeleteFunc(l.own[i], func(w laneWord) bool { return reached[w.addr] == l.all })
		for k, w := range l.own[i] {
			l.names[w.addr] = reached[w.addr]
			l.place[w.addr] = int64(k) + 1
			own[w.addr] = true
		}
	}
	for k, tm := range s.timers {
		var set laneSet
		g := s.naming(-1, &set)
		g.closure(tm.callback)
		g.address(tm.handle)
		g.address(tm.ctx)
		for i := range l.n {
			if set>>i&1 != 0 {
				l.timers[i] = append(l.timers[i], laneTimer{k, tm.due, tm.period})
			}
		}
	}
	return own
}

// laneElement is a setup variable, slice element or struct with the words in it
// that can hold references.
type laneElement struct {
	start, size int64
	typ         types.Type
	cells       []rootCell
	lanes       laneSet
}

// findOwners finds the other setup data that belongs to lanes, such as a table
// entry or a record that leads to a slot. An element belongs to the lanes that
// it reaches over the fewest structs, so a worker's record may also point back
// at a struct that leads everywhere. What only such an element leads to belongs
// to the same lanes.
func (l *lanes) findOwners(s *image, cells map[int64]rootCell, addrs []int64) {
	// single holds the elements with one reference. They add no distance.
	var single, records []*laneElement
	var last *laneElement
	for _, addr := range addrs {
		if l.names[addr] != 0 {
			continue
		}
		if last != nil && addr < last.start+last.size {
			last.cells = append(last.cells, cells[addr])
			continue
		}
		obj := s.objects[s.objectAt(addr)]
		typ := obj.elem
		for {
			a, ok := typ.Underlying().(*types.Array)
			if !ok || special(typ) != "" {
				break
			}
			typ = a.Elem()
		}
		size := width(typ)
		if _, ok := typ.(*backing); ok {
			size = obj.size
		}
		last = &laneElement{start: addr - (addr-obj.base)%size, size: size, typ: s.canonical(typ), cells: []rootCell{cells[addr]}}
		records = append(records, last)
	}
	records = slices.DeleteFunc(records, func(e *laneElement) bool {
		if len(e.cells) == 1 {
			single = append(single, e)
		}
		return len(e.cells) == 1
	})
	// first holds the lanes of the first element of each type, and twins the
	// types with elements of different lanes.
	first, twins := map[types.Type]laneSet{}, map[types.Type]bool{}
	var tied []int64
	settle := func(elems *[]*laneElement) bool {
		var found []*laneElement
		*elems = slices.DeleteFunc(*elems, func(e *laneElement) bool {
			for _, c := range e.cells {
				s.visiting(func(addr, size int64) int64 {
					e.lanes |= l.named(-1, addr, size)
					return addr
				}).word(c.kind, c.typ, s.load(c.addr))
			}
			if e.lanes == 0 {
				return false
			}
			if set, ok := first[e.typ]; !ok {
				first[e.typ] = e.lanes
			} else if set != e.lanes {
				twins[e.typ] = true
			}
			found = append(found, e)
			return true
		})
		for _, e := range found {
			// A reference to an element tells lanes apart only if another
			// lane has one too. A queue with a leader is common data.
			if !twins[e.typ] || e.lanes == l.all {
				continue
			}
			for addr := e.start; addr < e.start+e.size; addr++ {
				if l.names[addr] == 0 {
					l.names[addr] = e.lanes
					tied = append(tied, addr)
				}
			}
		}
		return len(found) > 0
	}
	for changed := true; changed; {
		for settle(&single) {
		}
		changed = settle(&records)
	}
	reached := map[int64]laneSet{}
	for len(tied) > 0 {
		addr := tied[0]
		tied = tied[1:]
		c, ok := cells[addr]
		if !ok {
			continue
		}
		set := l.names[addr] | reached[addr]
		s.setupRefs(c, s.load(addr), func(at int64) {
			if l.names[at] == 0 && reached[at]|set != reached[at] {
				reached[at] |= set
				tied = append(tied, at)
			}
		})
	}
	for addr, set := range reached {
		if set != l.all {
			l.names[addr] = set
		}
	}
}

// findShapes identifies the setup data of each lane. Two lanes may trade places
// only if their data had the same values after setup, with references between
// corresponding words.
func (s *image) findShapes(cells map[int64]rootCell) {
	l := s.indexed
	var linked laneSet
	shapes := make([][]int64, l.n)
	for i := range l.n {
		g := s.visiting(func(addr, size int64) int64 {
			if to := l.local(addr, size, i); to != 0 {
				return to
			}
			set := l.named(i, addr, size)
			if l.n == 2 && set != 0 {
				// The other lane is always the same one.
				if to := l.local(addr, size, 1-i); to != 0 {
					return -to
				}
			}
			linked |= set
			return addr
		})
		add := func(x ...int64) { shapes[i] = append(shapes[i], x...) }
		if t := s.actors[l.first+i].clone(); len(t.frames) > 0 {
			f := t.frames[0]
			add(f.id)
			for j, v := range f.fn.FreeVars {
				add(g.word(s.wordKind(v.Type()), v.Type(), f.regs[j]))
			}
		}
		for _, c := range l.columns {
			for at := c.base + int64(i)*c.size; at < c.base+int64(i+1)*c.size; at++ {
				if r, ok := cells[at]; ok {
					add(g.word(r.kind, r.typ, s.load(at)))
				}
			}
		}
		for _, w := range l.own[i] {
			switch {
			case w.addr == l.captures[i]:
				// The worker's own number. Another word with the same
				// value may be a weight that the code compares with a
				// constant.
			case w.typ != nil:
				add(g.word(w.kind, w.typ, w.initial))
			default:
				add(w.initial)
			}
		}
		for _, k := range l.timers[i] {
			tm := s.timers[k.index]
			add(g.closure(tm.callback), g.address(tm.handle), g.address(tm.ctx), tm.due, tm.period)
		}
	}
	for i, x := range shapes {
		if linked>>i&1 != 0 || l.scan != "" {
			x = append(x, int64(i))
		}
		l.shapes[i] = s.pack(x...)
	}
}
