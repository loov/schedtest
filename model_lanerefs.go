package schedtest

import (
	"fmt"
	"go/types"
	"slices"
	"sort"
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
	// moving gives the lane that each object allocated after setup refers
	// to. It is set only while checkLaneRefs looks at one state.
	moving []int
	// accepted marks the IDs of actors outside the group that keep no
	// reference to a lane.
	accepted []bool
}

// manyLanes stands for a reference to several lanes but not all.
const manyLanes = -1

// laneCell is a setup word that can hold a reference.
type laneCell struct {
	rootCell
	offset  int   // position within a lane's columns
	initial int64 // value after setup
	foreign bool  // initial refers to another lane
	clean   int64 // last shared value that passed the check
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
func (l *lanes) owner(addr, size int64) int {
	end := int64(len(l.owners))
	if addr <= 0 || addr >= end {
		return 0
	}
	owner := 0
	for _, o := range l.owners[addr:min(addr+size, end)] {
		owner = joinLanes(owner, o)
	}
	if owner == manyLanes && l.lanesAt(addr, size).full() {
		return 0
	}
	return owner
}

// laneSet marks the lanes that an object refers to.
type laneSet []bool

func (s laneSet) full() bool { return !slices.Contains(s, false) }

// lanesAt lists the lanes that the size words at addr belong to.
func (l *lanes) lanesAt(addr, size int64) laneSet {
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
	for at := max(addr, 0); at < min(addr+size, int64(len(l.owners))); at++ {
		switch o := l.owners[at]; o {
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
	return s.indexed.owner(addr, size)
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

// ownRefs renames the references that a lane's actor or slot holds.
func (s *image) ownRefs(index int) *collector {
	l := s.indexed
	return s.visitor(func(addr, size int64) int64 {
		switch s.laneRef(addr, size) {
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
	return s.visitor(func(addr, size int64) int64 {
		if s.laneRef(addr, size) != 0 {
			panic(laneError(what() + " refers to one actor or its slot. Only that actor may keep such a reference, in its own variables or slot. Otherwise search without Symmetry"))
		}
		return addr
	})
}

// otherRefs rejects references to a slot in an actor outside the group.
func (s *image) otherRefs(id int) *collector {
	return s.visitor(func(addr, size int64) int64 {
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
		s.visitor(func(addr, size int64) int64 {
			lane = joinLanes(lane, ref(addr, size))
			return addr
		}).word(r.kind, r.typ, s.load(r.addr))
		return lane
	}
	for _, r := range s.setupRoots() {
		cell := laneCell{rootCell: r, initial: s.load(r.addr)}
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
	s.findOwners()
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
				s.visitor(func(addr, size int64) int64 {
					lanes := l.lanesAt(addr, size)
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
	moving := len(s.objects) > s.fixed && s.findMoving()
	for _, tm := range s.timers {
		g := s.sharedRefs(func() string { return "a pending timer" })
		g.closure(tm.callback)
		g.address(tm.handle)
		g.address(tm.ctx)
	}
	for i := range l.sharedCells {
		c := &l.sharedCells[i]
		x := s.load(c.addr)
		if x == 0 || x == c.initial || x == c.clean && !moving {
			continue
		}
		s.sharedRefs(func() string { return s.resource(c.addr) }).word(c.kind, c.typ, x)
		c.clean = x
	}
	if !moving {
		return
	}
	// A lane can reach its slot through an object it allocated, such as a
	// variable that a nested closure captures. Nothing else may refer to
	// that object. Which objects those are differs between states, so the
	// cached results for the actors do not apply.
	for id := range s.actors {
		t := s.actors[id].clone()
		g := s.otherRefs(id)
		if index := id - l.first; index >= 0 && index < l.n {
			g = s.ownRefs(index)
			for _, c := range l.slotCells[index] {
				if x := s.load(c.addr); !c.foreign || x != c.initial {
					g.word(c.kind, c.typ, x)
				}
			}
		}
		g.waits(&t)
		g.continuation(&t)
	}
}

// findMoving sets moving for the dynamic objects of a state and reports
// whether any of them refers to a lane.
func (s *image) findMoving() bool {
	l := s.indexed
	objects := s.objects[s.fixed:]
	l.moving = slices.Grow(l.moving[:0], len(objects))[:len(objects)]
	clear(l.moving)
	var lane int
	g := s.visitor(func(addr, size int64) int64 {
		lane = joinLanes(lane, s.laneRef(addr, size))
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
	return found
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
