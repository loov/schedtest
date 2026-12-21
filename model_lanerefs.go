package schedtest

import (
	"cmp"
	"fmt"
	"go/types"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// Symmetry sorts the lanes, so two states with a pair of lanes swapped share
// a key. The address of a slot does not move with the sort, and neither does
// the handle of an actor. The lane's own
// references are renamed to lane zero's slot. A reference held anywhere else
// names one particular lane, and states that differ in which lane it names
// would merge, so it is a laneError.
//
// A word that still has its value from setup is exempt. A table of pointers
// built in setup names the lanes by position, like the declared slices do,
// and the scenario promises to treat every position alike.

// laneRefs records which setup words refer to lanes. It counts lanes from
// one, so that zero stands for memory of no particular lane.
type laneRefs struct {
	slotCells   [][]laneCell // by lane
	sharedCells []laneCell
	// owners gives the lane that a setup word belongs to because its
	// object leads to that lane's slot, like a worker struct that keeps a
	// pointer to its slot. several lists the lanes of the words marked
	// manyLanes.
	owners  []int
	several map[int64][]int
	captured
	// moving gives the lane that each object allocated after setup refers
	// to. It is set only while checkLaneRefs looks at one state.
	moving []int
	// accepted marks the IDs of actors outside the group that keep no
	// reference to a lane.
	accepted []bool
	// heaps marks the actors that passed the check in a state whose
	// allocated objects refer to lanes.
	heaps map[laneCheck]struct{}
}

// captured lists the setup data that workers reach through variables of their
// own, like a per-worker struct made in the loop that starts them. Lanes does
// not declare it, so it stays in place when symmetry sorts the lanes. The key
// of a lane includes the words that changed instead. Two lanes then trade
// places only if their data is alike.
type captured struct {
	words [][]laneWord // by lane, equal positions correspond
	// links lists by lane the words of other lanes that refer to its slot.
	// The lane keeps its place while such a word has its value from setup.
	links [][]laneWord
	// readers gives the lane whose words or links include a setup word, or
	// manyLanes.
	readers []int
	// listed is readers for the captured words that other setup data refers
	// to, such as a table of the workers' structs, and zero elsewhere.
	listed  []int
	reached map[[2]int64]bool // lane and address of each captured word
}

// laneWord is a setup word and its value after setup.
type laneWord struct{ addr, initial int64 }

// laneCheck identifies what the references of an actor can reach. heap is the
// ID that findMoving returned.
type laneCheck struct {
	actor actorKey
	id    int
	heap  int64
}

// manyLanes stands for a reference to several lanes but not all.
const manyLanes = -1

// laneCell is a setup word that can hold a reference.
type laneCell struct {
	rootCell
	offset  int   // position within a lane's columns
	initial int64 // value after setup
	foreign bool  // initial refers to another lane
	names   bool  // initial names a lane and no lane's key includes the word
	clean   int64 // last shared value that passed the check
	heap    int64 // ID from findMoving for clean
	// kept and lost report whether clean still has and no longer has a
	// reference from setup that names a lane. Only a map can do both.
	kept, lost bool
}

func joinLanes(a, b int) int {
	switch {
	case a == 0 || a == b:
		return b
	case b == 0:
		return a
	}
	return manyLanes
}

// slot returns the lane whose column slot or captured index lies in the size
// words at addr, or whose actor addr stands for. A whole column belongs to no
// lane.
func (l *lanes) slot(addr, size int64) int {
	if i := addr - actorRef - 1 - int64(l.first); i >= 0 && i < int64(l.n) {
		return int(i) + 1
	}
	if addr <= 0 || addr >= stackBase {
		return 0
	}
	for _, c := range l.columns {
		end := c.base + int64(l.n)*c.size
		from, to := max(addr, c.base), min(addr+size, end)
		if from >= to || from == c.base && to == end {
			continue
		}
		i := (from - c.base) / c.size
		if (to-1-c.base)/c.size != i {
			return manyLanes
		}
		return int(i) + 1
	}
	return slices.Index(l.captures, addr) + 1
}

// owner returns the lane that the setup objects at addr belong to. A
// reference to objects of every lane is a table and belongs to none.
func (l *lanes) owner(owners []int, addr, size int64) int {
	end := int64(len(owners))
	if addr <= 0 || addr >= end {
		return 0
	}
	owner := 0
	for _, o := range owners[addr:min(addr+size, end)] {
		owner = joinLanes(owner, o)
	}
	if owner == manyLanes && l.lanesAt(owners, addr, size).full() {
		return 0
	}
	return owner
}

// laneSet marks the lanes that an object refers to.
type laneSet []bool

func (s laneSet) full() bool { return !slices.Contains(s, false) }

// lanesAt lists the lanes that the size words at addr belong to.
func (l *lanes) lanesAt(owners []int, addr, size int64) laneSet {
	set := make(laneSet, l.n)
	if lane := l.slot(addr, size); lane > 0 {
		set[lane-1] = true
		return set
	}
	for _, c := range l.columns {
		from, to := max(addr, c.base), min(addr+size, c.base+int64(l.n)*c.size)
		for at := from; at < to; at++ {
			set[(at-c.base)/c.size] = true
		}
	}
	for at := max(addr, 0); at < min(addr+size, int64(len(owners))); at++ {
		switch o := owners[at]; o {
		case 0:
		case manyLanes:
			for _, lane := range l.several[at] {
				set[lane] = true
			}
		default:
			set[o-1] = true
		}
	}
	return set
}

// slotRef returns the lane that a reference reaches directly or through
// objects allocated after setup.
func (s *image) slotRef(addr, size int64) int {
	l := s.indexed
	if len(l.moving) == 0 || addr < s.fixedEnd || addr >= stackBase {
		return l.slot(addr, size)
	}
	i := sort.Search(len(s.objects), func(i int) bool { return s.objects[i].base > addr }) - 1
	return l.moving[i-s.fixed]
}

// laneRef returns the lane that a reference names. Every check goes through
// it. A setup object that belongs to a lane names it like the slot does.
func (s *image) laneRef(addr, size int64) int {
	if lane := s.slotRef(addr, size); lane != 0 {
		return lane
	}
	return s.indexed.owner(s.indexed.owners, addr, size)
}

// storedRef is laneRef for a reference in memory instead of a variable of an
// actor. There a worker's captured data names the worker as well, if another
// actor can tell whose it is.
func (s *image) storedRef(addr, size int64) int {
	if lane := s.laneRef(addr, size); lane != 0 {
		return lane
	}
	return s.indexed.owner(s.indexed.listed, addr, size)
}

// local maps an address in lane index to the same offset in lane zero, so
// equivalent lanes share a key. Other addresses are returned unchanged.
func (l *lanes) local(addr int64, index int) int64 {
	if addr > actorRef {
		return addr - int64(index)
	}
	for _, c := range l.columns {
		if start := c.base + int64(index)*c.size; addr >= start && addr < start+c.size {
			return addr - int64(index)*c.size
		}
	}
	if index < len(l.captures) && addr != 0 && addr == l.captures[index] {
		return l.captures[0]
	}
	return addr
}

// ownRefs renames the references that a lane's actor holds.
func (s *image) ownRefs(index int) *collector {
	return s.renameRefs(index, func(addr, size int64) int {
		lane := s.laneRef(addr, size)
		if lane != 0 && s.indexed.reached[[2]int64{int64(index), addr}] {
			// The actor captured this data. If it leads to another lane,
			// the links keep that one in place.
			return 0
		}
		return lane
	})
}

// slotRefs renames the references in a lane's slot.
func (s *image) slotRefs(index int) *collector { return s.renameRefs(index, s.storedRef) }

func (s *image) renameRefs(index int, ref func(addr, size int64) int) *collector {
	l := s.indexed
	return s.visiting(func(addr, size int64) int64 {
		switch ref(addr, size) {
		case 0:
			return addr
		case index + 1:
			return l.local(addr, index)
		}
		panic(laneError(fmt.Sprintf("actor %d refers to another lane. An indexed actor may keep a pointer to its own slot only", l.first+index)))
	})
}

// sharedRefs rejects references to a lane in memory that several actors can
// read. what names that memory.
func (s *image) sharedRefs(what func() string) *collector {
	return s.visiting(func(addr, size int64) int64 {
		if s.storedRef(addr, size) != 0 {
			panic(laneError(what() + " refers to one actor or its slot. Only that actor may keep such a reference, in its own variables or slot. Otherwise search without Symmetry"))
		}
		return addr
	})
}

// otherRefs rejects references to a slot in an actor outside the group.
func (s *image) otherRefs(id int) *collector {
	return s.visiting(func(addr, size int64) int64 {
		if s.laneRef(addr, size) != 0 {
			panic(laneError(fmt.Sprintf("actor %d keeps a reference to one indexed actor or its slot across a scheduling point. Read the slots in one step, such as under a mutex, or search without Symmetry", id)))
		}
		return addr
	})
}

// findLaneRefs records the reference words in setup memory and the lanes
// that setup objects belong to. It runs once, on the initial state.
func (s *image) findLaneRefs() {
	l := s.indexed
	l.slotCells = make([][]laneCell, l.n)
	l.owners = make([]int, s.fixedEnd)
	refers := func(r rootCell, ref func(addr, size int64) int) int {
		lane := 0
		s.visiting(func(addr, size int64) int64 {
			lane = joinLanes(lane, ref(addr, size))
			return addr
		}).word(r.kind, r.typ, s.load(r.addr))
		return lane
	}
	for _, r := range s.setupRoots() {
		x := s.load(r.addr)
		cell := laneCell{rootCell: r, initial: x, clean: x}
		offset, index := int64(0), -1
		for _, c := range l.columns {
			if at := r.addr - c.base; at >= 0 && at < int64(l.n)*c.size {
				index = int(at / c.size)
				cell.offset = int(offset + at%c.size)
			}
			offset += c.size
		}
		if index >= 0 {
			lane := refers(r, l.slot)
			cell.foreign = lane != 0 && lane != index+1
			l.slotCells[index] = append(l.slotCells[index], cell)
		} else if len(s.scratchWords) == 0 || s.scratchWords[r.addr] == 0 {
			l.sharedCells = append(l.sharedCells, cell)
		}
	}
	s.findCaptured()
	s.findListed()
	s.findOwners()
	for i := range l.sharedCells {
		c := &l.sharedCells[i]
		c.names = l.readers[c.addr] == 0 && s.namesLane(func(g *collector) { g.word(c.kind, c.typ, c.initial) })
	}
}

// findCaptured follows the variables that the workers capture, in all lanes
// at once, and records the data that differs between them. Data that every
// lane reaches the same way is shared.
func (s *image) findCaptured() {
	l := s.indexed
	l.captured = captured{
		words: make([][]laneWord, l.n), links: make([][]laneWord, l.n), reached: map[[2]int64]bool{},
		readers: make([]int, s.fixedEnd), listed: make([]int, s.fixedEnd),
	}
	cells := map[int64]rootCell{}
	for _, r := range s.setupRoots() {
		cells[r.addr] = r
	}
	type ref struct{ addr, size int64 }
	var queue [][]ref // by lane
	// follow queues the references in one word of each lane.
	follow := func(roots []rootCell, words []int64) {
		refs, most := make([][]ref, l.n), 0
		for i, r := range roots {
			if r.typ == nil {
				continue
			}
			s.visiting(func(addr, size int64) int64 {
				refs[i] = append(refs[i], ref{addr, size})
				return addr
			}).word(r.kind, r.typ, words[i])
			most = max(most, len(refs[i]))
		}
		for k := range most {
			tuple := make([]ref, l.n)
			for i := range refs {
				if k < len(refs[i]) {
					tuple[i] = refs[i][k]
				}
			}
			if slices.ContainsFunc(tuple, func(r ref) bool { return r != tuple[0] }) {
				queue = append(queue, tuple)
			}
		}
	}
	// link keeps the lanes in place that the word at addr of lane i refers
	// to. With two lanes the other one is always the same.
	link := func(i int, addr int64) {
		r, ok := cells[addr]
		if !ok || l.n == 2 {
			return
		}
		s.visiting(func(to, size int64) int64 {
			lanes := l.lanesAt(nil, to, size)
			for j, named := range lanes {
				if named && j != i && !lanes.full() {
					l.links[j] = append(l.links[j], laneWord{addr, s.load(addr)})
					l.readers[addr] = joinLanes(l.readers[addr], j+1)
				}
			}
			return to
		}).word(r.kind, r.typ, s.load(addr))
	}
	for i, slots := range l.slotCells {
		for _, c := range slots {
			link(i, c.addr)
		}
	}
	frames, most := make([]frame, l.n), 0
	for i := range frames {
		if t := s.actors[l.first+i].clone(); len(t.frames) > 0 {
			frames[i] = t.frames[0]
			most = max(most, len(frames[i].fn.FreeVars))
		}
	}
	roots, words := make([]rootCell, l.n), make([]int64, l.n)
	for j := range most {
		clear(roots)
		for i, f := range frames {
			if f.function != nil && j < len(f.fn.FreeVars) {
				typ := f.fn.FreeVars[j].Type()
				roots[i], words[i] = rootCell{0, s.wordKind(typ), typ}, f.regs[j]
			}
		}
		follow(roots, words)
	}
	for len(queue) > 0 {
		tuple := queue[0]
		queue = queue[1:]
		fresh, most := false, int64(0)
		for i, r := range tuple {
			o := sort.Search(len(s.objects), func(o int) bool { return s.objects[o].base > r.addr }) - 1
			if o < 0 || r.addr <= 0 || r.addr >= s.fixedEnd || slices.Contains(l.lanesAt(nil, r.addr, r.size), true) ||
				len(s.scratchWords) > 0 && s.scratchWords[r.addr] != 0 {
				tuple[i] = ref{}
				continue
			}
			if _, ok := s.objects[o].elem.(*backing); ok {
				r = ref{s.objects[o].base, s.objects[o].size}
			}
			tuple[i] = r
			most = max(most, r.size)
			for k := range r.size {
				fresh = fresh || !l.reached[[2]int64{int64(i), r.addr + k}]
			}
		}
		if !fresh {
			continue
		}
		for k := range most {
			clear(roots)
			for i, r := range tuple {
				var w laneWord
				// The list of all contexts is not part of the program.
				if c := cells[r.addr+k]; k < r.size && !(k == ctxNext && s.isContext(r.addr)) {
					w = laneWord{r.addr + k, s.load(r.addr + k)}
					l.reached[[2]int64{int64(i), w.addr}] = true
					l.readers[w.addr] = joinLanes(l.readers[w.addr], i+1)
					roots[i], words[i] = c, w.initial
					link(i, w.addr)
				}
				l.words[i] = append(l.words[i], w)
			}
			follow(roots, words)
		}
	}
}

// findListed marks the captured data that setup also stored elsewhere.
func (s *image) findListed() {
	l := s.indexed
	for _, c := range l.sharedCells {
		if l.readers[c.addr] != 0 {
			continue
		}
		s.visiting(func(addr, size int64) int64 {
			for at := max(addr, 0); at < min(addr+size, s.fixedEnd); at++ {
				l.listed[at] = l.readers[at]
			}
			return addr
		}).word(c.kind, c.typ, c.initial)
	}
}

// isContext reports whether a context starts at addr.
func (s *image) isContext(addr int64) bool {
	i := sort.Search(len(s.objects), func(i int) bool { return s.objects[i].base >= addr })
	if i == len(s.objects) || s.objects[i].base != addr {
		return false
	}
	b, ok := s.objects[i].elem.(*backing)
	return ok && b.kind == contextStorage
}

// capturedKey returns an ID for the captured words of a lane that changed and
// the links that keep it in place, or zero.
func (s *image) capturedKey(index int) int64 {
	l := s.indexed
	var changed []int64
	for k, w := range l.words[index] {
		if x := s.load(w.addr); x != w.initial {
			changed = append(changed, int64(k), x)
		}
	}
	for _, w := range l.links[index] {
		if s.load(w.addr) == w.initial {
			changed = append(changed, -w.addr)
		}
	}
	if changed == nil {
		return 0
	}
	return s.pack(changed...)
}

// laneElement is a setup variable, slice element or struct with the words in
// it that can hold references.
type laneElement struct {
	start, size int64
	typ         types.Type
	cells       []rootCell
	lanes       laneSet
	// common is set if the element also refers to a slot of every lane, or
	// if it refers to several lanes.
	common bool
}

// findOwners decides which setup objects belong to a lane. An element belongs
// to the lanes that it reaches over the fewest structs, so a worker's record
// may also point back at a struct that leads everywhere.
func (s *image) findOwners() {
	l := s.indexed
	l.several = map[int64][]int{}
	// single holds the elements with one reference. They add no distance.
	var single, records []*laneElement
	var last *laneElement
	for _, c := range l.sharedCells {
		if last != nil && c.addr < last.start+last.size {
			last.cells = append(last.cells, c.rootCell)
			continue
		}
		i := sort.Search(len(s.objects), func(i int) bool { return s.objects[i].base > c.addr }) - 1
		if i < 0 {
			continue
		}
		obj := s.objects[i]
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
		last = &laneElement{start: c.addr - (c.addr-obj.base)%size, size: size, typ: s.canonical(typ), cells: []rootCell{c.rootCell}}
		records = append(records, last)
	}
	records = slices.DeleteFunc(records, func(e *laneElement) bool {
		if len(e.cells) > 1 {
			return false
		}
		single = append(single, e)
		return true
	})
	// named holds the lanes of the first element of each type, and twins the
	// types with elements of different lanes.
	named, twins := map[types.Type]laneSet{}, map[types.Type]bool{}
	settle := func(elems *[]*laneElement) bool {
		var found []*laneElement
		*elems = slices.DeleteFunc(*elems, func(e *laneElement) bool {
			set := make(laneSet, l.n)
			for _, c := range e.cells {
				s.visiting(func(addr, size int64) int64 {
					lanes := l.lanesAt(l.owners, addr, size)
					if lanes.full() {
						e.common = true
						return addr
					}
					for i, ok := range lanes {
						e.common = e.common || ok && slices.Contains(set, true) && !set[i]
						set[i] = set[i] || ok
					}
					return addr
				}).word(c.kind, c.typ, s.load(c.addr))
			}
			if !slices.Contains(set, true) {
				return false
			}
			e.lanes = set
			if first, ok := named[e.typ]; !ok {
				named[e.typ] = set
			} else if !slices.Equal(first, set) {
				twins[e.typ] = true
			}
			found = append(found, e)
			return true
		})
		for _, e := range found {
			// A queue that holds all slots and a leader is common data,
			// although it leads to one slot. It is one lane's record only
			// if another lane has one too.
			if e.common && !twins[e.typ] || e.lanes.full() {
				continue
			}
			var lanes []int
			for i, ok := range e.lanes {
				if ok {
					lanes = append(lanes, i)
				}
			}
			for addr := e.start; addr < e.start+e.size; addr++ {
				l.owners[addr] = lanes[0] + 1
				if len(lanes) > 1 {
					l.owners[addr] = manyLanes
					l.several[addr] = lanes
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
}

// checkLaneRefs rejects a state in which something other than a lane's own
// actor or slot refers to that lane.
func (s *image) checkLaneRefs() {
	l := s.indexed
	defer func() { l.moving = l.moving[:0] }()
	var heap int64
	if len(s.objects) > s.fixed {
		heap = s.findMoving()
	}
	for _, tm := range s.timers {
		g := s.sharedRefs(func() string { return "a pending timer" })
		g.closure(tm.callback)
		g.address(tm.handle)
		g.address(tm.ctx)
	}
	kept, lost := false, false
	for i := range l.sharedCells {
		c := &l.sharedCells[i]
		x := s.load(c.addr)
		if x == c.initial {
			kept = kept || c.names
			continue
		}
		if x != c.clean || heap != c.heap {
			g := s.sharedRefs(func() string { return s.setupName(c.addr) })
			if lane := l.readers[c.addr]; lane > 0 {
				// The lane's key includes this word.
				g = s.slotRefs(lane - 1)
			}
			if b, ok := c.typ.(*backing); ok && b.kind == mapStorage {
				s.checkMap(c, b, x, g)
			} else {
				g.word(c.kind, c.typ, x)
				c.kept, c.lost = false, c.names
			}
			c.clean, c.heap = x, heap
		}
		kept, lost = kept || c.kept, lost || c.lost
	}
	if kept && lost {
		panic(laneError("the actors changed some of the references to single slots that setup stored and left others. Search without Symmetry"))
	}
	if heap == 0 {
		return
	}
	// A lane can reach its slot through an object it allocated, such as a
	// variable that a nested closure captures. Nothing else may refer to
	// that object. Which objects those are differs between states, so the
	// results for the actors hold only for the same heap ID.
	for id := range s.actors {
		index := id - l.first
		if index >= 0 && index < l.n {
			var g *collector
			for _, c := range l.slotCells[index] {
				if x := s.load(c.addr); x != 0 && (!c.foreign || x != c.initial) {
					if g == nil {
						g = s.slotRefs(index)
					}
					g.word(c.kind, c.typ, x)
				}
			}
		}
		if len(s.actors[id].frames) == 0 {
			continue
		}
		check := laneCheck{s.actors[id].key(), id, heap}
		if _, ok := l.heaps[check]; ok {
			continue
		}
		t := s.actors[id].clone()
		g := s.otherRefs(id)
		if index >= 0 && index < l.n {
			g = s.ownRefs(index)
		}
		g.waits(&t)
		g.continuation(&t)
		l.heaps[check] = struct{}{}
		s.retained += int64(reflect.TypeFor[laneCheck]().Size())
	}
}

// setupName describes the setup word at addr in terms of the source: a
// variable, or the fields and elements that lead to the word from one.
func (s *image) setupName(addr int64) string {
	if addr == s.contextRoot {
		return "a context"
	}
	if name := s.setupPath(addr, map[int64]bool{}); name != "" {
		return name
	}
	i := sort.Search(len(s.objects), func(i int) bool { return s.objects[i].base > addr }) - 1
	if b, ok := s.objects[i].elem.(*backing); ok {
		switch b.kind {
		case mapStorage:
			return "a map from setup"
		case queueStorage:
			return "a channel from setup"
		}
		return "a value from setup"
	}
	return "a " + types.TypeString(s.objects[i].elem, func(p *types.Package) string { return p.Name() }) + " from setup"
}

// setupPath returns the path to addr from a setup variable, or an empty
// string. seen lists the objects on the path so far.
func (s *image) setupPath(addr int64, seen map[int64]bool) string {
	i := sort.Search(len(s.objects), func(i int) bool { return s.objects[i].base > addr }) - 1
	obj := s.objects[i]
	path, _ := s.word(obj, addr-obj.base)
	switch label := s.labels[obj.base]; label {
	case "", "complit", "new", "slicelit", "makeslice", "varargs":
		// The compiler names these after the expression that makes them.
		path = strings.TrimPrefix(path, cmp.Or(label, fmt.Sprintf("heap[%d]", obj.base)))
	default:
		return path
	}
	if _, ok := obj.elem.(*backing); ok {
		path = ""
	}
	seen[obj.base] = true
	for _, c := range s.indexed.sharedCells {
		if from := s.objects[sort.Search(len(s.objects), func(i int) bool { return s.objects[i].base > c.addr })-1]; seen[from.base] {
			continue
		}
		found := false
		s.visiting(func(to, _ int64) int64 {
			found = found || to == obj.base
			return to
		}).word(c.kind, c.typ, c.initial)
		if found {
			if parent := s.setupPath(c.addr, seen); parent != "" {
				return parent + path
			}
		}
	}
	return ""
}

// checkMap checks the entries that map cell c did not have after setup.
func (s *image) checkMap(c *laneCell, b *backing, x int64, g *collector) {
	word := func(g *collector, key, value int64) {
		if b.key != nil {
			g.word(g.wordKind(b.key), b.key, key)
		}
		g.value(b.elem, value)
	}
	old, now := s.values[c.initial], s.values[x]
	same := map[[2]int64]bool{}
	for i := 0; i < len(old); i += 2 {
		same[[2]int64{old[i], old[i+1]}] = false
	}
	for i := 0; i < len(now); i += 2 {
		e := [2]int64{now[i], now[i+1]}
		if _, ok := same[e]; ok {
			same[e] = true
			continue
		}
		word(g, e[0], e[1])
	}
	c.kept, c.lost = false, false
	if !c.names {
		return
	}
	for e, ok := range same {
		if s.namesLane(func(g *collector) { word(g, e[0], e[1]) }) {
			c.kept, c.lost = c.kept || ok, c.lost || !ok
		}
	}
}

// namesLane reports whether visit passes a reference to one lane.
func (s *image) namesLane(visit func(*collector)) bool {
	found := false
	visit(s.visiting(func(addr, size int64) int64 {
		found = found || s.storedRef(addr, size) != 0
		return addr
	}))
	return found
}

// findMoving sets moving for the dynamic objects of a state. It returns an ID
// for the lanes and addresses of these objects, or zero if none of them refers
// to a lane.
func (s *image) findMoving() int64 {
	l := s.indexed
	objects := s.objects[s.fixed:]
	l.moving = slices.Grow(l.moving[:0], len(objects))[:len(objects)]
	clear(l.moving)
	var lane int
	g := s.visiting(func(addr, size int64) int64 {
		lane = joinLanes(lane, s.storedRef(addr, size))
		return addr
	})
	found := false
	for changed := true; changed; {
		changed = false
		for i, obj := range objects {
			lane = 0
			if b, ok := obj.elem.(*backing); ok {
				b.cells(obj.size, func(j int64, t types.Type) { g.word(g.wordKind(t), t, s.load(obj.base+j)) })
			} else if layout := g.traceLayout(obj.elem); len(layout.cells) > 0 {
				for at := obj.base; at < obj.base+obj.size; at += layout.stride {
					for _, c := range layout.cells {
						g.word(c.kind, c.typ, s.load(at+c.addr))
					}
				}
			}
			if lane == manyLanes {
				panic(laneError("an object allocated by the actors refers to the slots of several actors"))
			}
			if lane != l.moving[i] {
				l.moving[i] = lane
				changed, found = true, true
			}
		}
	}
	if !found {
		return 0
	}
	key := make([]int64, 0, 2*len(objects))
	for i, obj := range objects {
		key = append(key, obj.base, int64(l.moving[i]))
	}
	return s.pack(key...)
}

// otherActor returns the ID of an actor outside the group after checking
// that it keeps no reference to a lane.
func (s *image) otherActor(id int) int64 {
	l := s.indexed
	key := int(s.actorID(&s.actors[id]))
	if key >= len(l.accepted) {
		l.accepted = append(l.accepted, make([]bool, key+1-len(l.accepted))...)
	}
	if !l.accepted[key] {
		t := s.actors[id].clone()
		g := s.otherRefs(id)
		g.waits(&t)
		g.continuation(&t)
		l.accepted[key] = true
	}
	return int64(key)
}
