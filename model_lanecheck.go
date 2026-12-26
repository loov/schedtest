package schedtest

import (
	"cmp"
	"fmt"
	"go/types"
	"hash/maphash"
	"maps"
	"math/bits"
	"slices"
	"time"

	"golang.org/x/tools/go/ssa"

	"github.com/loov/schedtest/internal/symcheck"
)

// laneCheckOrders is the number of ways to rename the lanes that laneChecker
// tries for each step, enough for all orders of three lanes and for every pair
// of four.
const laneCheckOrders = 6

// asymmetry stops a walk that could miss a failure, because renaming the
// workers changes what the program does or the search skipped too much.
// Explore then searches without merging. An error would reject programs that
// never look at the difference.
type asymmetry struct {
	what string
	cut  bool // a limit ended the test, which found nothing
}

func (e *asymmetry) Error() string { return e.what }

// unnamed is what the checker reports if it cannot rename the lanes of a state,
// so that a state that it cannot test never counts as a good one.
const unnamed = "it leads to data that the test cannot assign to a worker"

// laneChecker tests the assumption behind Lanes on the states of one walk.
//
// Let P rename the lanes of a state. The walk visits one state r for each set
// of states P(r). It misses nothing under three conditions.
//
//   - For every r that it visits, every P and every actor i, the step of actor
//     P(i) from P(r) leads to P(r') if the step of i from r leads to r'.
//   - States with one key are P(r) for one r.
//   - If the walk skips actor j in r, some P with P(r) = r maps an actor that
//     it does not skip to j.
//
// By induction each reachable state is then P(r) for some r that the walk
// visits. mirror tests the first condition, checkKey the second and checkSkips
// the third.
//
// It would not do to compare the steps of two states that the walk merged.
// Their successors have one key too, but the walk goes on from only one of
// them, so a difference that shows two steps later stays hidden.
type laneChecker struct {
	p *program
	l *lanes
	// group tells that l stands for actors with the same code and registers,
	// which declared no lanes. Such actors trade places without a key.
	group    bool
	deadline time.Time
	every    int // see symcheck.States
	states   int
	// orders lists ways to rename the lanes, which are all of them for up to
	// three lanes and otherwise those that trade two. turn is the first one
	// for the next step.
	orders [][]int
	count  int
	turn   int
	// sorted holds a hash of the state with sorted lanes by key.
	sorted map[string]uint64
	entry  laneEntry // reused by checkKey
	// images, steps and work hold the states of a check.
	images [2]image
	next   image
	steps  [2]image
	work   workspace
	err    *asymmetry
}

// newLaneChecker returns nil if no lanes trade places or the test is off.
func newLaneChecker(p *program, l *lanes, group bool, deadline time.Time) *laneChecker {
	if symcheck.States <= 0 || l.scan != "" {
		return nil
	}
	k := &laneChecker{p: p, l: l, group: group, deadline: deadline, every: symcheck.States, sorted: map[string]uint64{}}
	if group && l.n > 16 {
		// Trading with the first actor generates all other orders. A
		// Group has no lane data and owns its checker for one search.
		k.count = l.n - 1
		l.swap = make([]int, l.n)
		for i := range l.swap {
			l.swap[i] = i
		}
		l.swaps = make([]*renaming, l.n)
		return k
	}
	for i := range l.n {
		for j := range i {
			if !group && l.shapes[i] != l.shapes[j] {
				continue // the setup data of the lanes keeps them apart
			}
			to := make([]int, l.n)
			for lane := range to {
				to[lane] = lane
			}
			to[i], to[j] = j, i
			k.orders = append(k.orders, to)
		}
	}
	if l.n == 3 && len(k.orders) == 3 {
		k.orders = append(k.orders, []int{1, 2, 0}, []int{2, 0, 1})
	}
	k.count = len(k.orders)
	if k.count == 0 {
		return nil
	}
	if l.renamings == nil {
		l.renamings = map[string]*renaming{}
		l.findPartners()
		// The cells are in address order. Group them here once for all
		// permutations so a check can skip unchanged pages in one step.
		for cells := l.cells; len(cells) > 0; {
			end := 1
			for end < len(cells) && cells[end].addr>>pageShift == cells[0].addr>>pageShift {
				end++
			}
			l.cellPages = append(l.cellPages, cells[:end:end])
			cells = cells[end:]
		}
	}
	return k
}

// order returns the order to use until the next call.
func (k *laneChecker) order(turn int) []int {
	if k.l.swap == nil {
		return k.orders[turn%k.count]
	}
	to := k.l.swap
	to[to[0]] = to[0] // undo the previous swap
	j := 1 + turn%k.count
	to[0], to[j] = j, 0
	return to
}

// visitTest returns a test for the states of one search that keeps them as
// ModelState values, unlike the lane walk. It tests every step from a state,
// including those that the search leaves out.
func (p *program) visitTest(checkers []*laneChecker) func(ModelState) error {
	checkers = slices.DeleteFunc(checkers, func(k *laneChecker) bool { return k == nil })
	if len(checkers) == 0 {
		return nil
	}
	seen := map[ModelState]bool{}
	keys := map[string]bool{}
	return func(id ModelState) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		s := p.view(id)
		if seen[id] || s.failure != "" {
			return firstAsymmetry(checkers)
		}
		seen[id] = true
		var e laneEntry
		key := []int64{int64(id)}
		known := false
		if !checkers[0].group {
			key = s.orbitKey(&e, nil, nil)
			text := string(p.key(key))
			known = keys[text]
			keys[text] = true
		}
		for _, k := range checkers {
			if k.arrived(key, e.skip, known, func() *image { return s }) {
				k.mirrorAll(s)
			}
		}
		return firstAsymmetry(checkers)
	}
}

// firstAsymmetry returns the first difference that one of the checkers saw.
func firstAsymmetry(checkers []*laneChecker) error {
	for _, k := range checkers {
		if k.err != nil {
			return k.err
		}
	}
	return nil
}

// mirrorAll tests every step from s.
func (k *laneChecker) mirrorAll(s *image) {
	try := func(c Choice) {
		if k.err == nil && k.step(&k.next, s, c) {
			k.mirror(s, &k.next, c)
		}
	}
	for id := range s.actors {
		if label, n := s.offer(id); n > 0 {
			try(Choice{Actor: id, Label: label})
		}
	}
	if d := s.delay(); d > 0 {
		try(Choice{Actor: -1, Delay: d})
	}
}

// selected decides whether to test the state with a key. The key decides, so
// that the tests spread over the search and runs repeat. The first states
// of a depth-first search lie close together. A key that is selected late was
// also selected before.
func (k *laneChecker) selected(key []int64) bool {
	rate := uint64(1)
	for n := (k.states - 1) / k.every; n > 0; n /= 2 {
		rate *= 2
	}
	if rate == 1 {
		return true
	}
	h := uint64(14695981039346656037)
	for _, x := range key {
		h = (h ^ uint64(x)) * 0x9E3779B97F4A7C15
		h ^= h >> 29
	}
	return h%rate == 0
}

// arrived tests the key of the state that a step leads to and the actors that
// the walk skips there. It returns whether to test the steps from the state.
func (k *laneChecker) arrived(key []int64, skip uint64, known bool, s func() *image) bool {
	if !known {
		k.states++
	}
	if k.err != nil || !k.selected(key) {
		return false
	}
	n := s()
	if !k.group {
		k.checkKey(n, key, known)
	}
	if !known && k.err == nil {
		if !k.group {
			k.checkSkips(n, skip)
		}
		k.checkOffers(n)
	}
	return !known
}

// checkOffers tests that renaming the lanes enables no actor. mirror starts
// from steps of the walk, so it does not see one that s does not offer.
func (k *laneChecker) checkOffers(s *image) {
	to := k.order(k.states)
	m, ok := s.renamed(&k.images[0], k.l, to)
	if !ok {
		k.fail(unnamed)
		return
	}
	for id := range s.actors {
		_, n := s.offer(id)
		if _, count := m.offer(k.renamedActor(id, to)); count != n {
			k.fail(fmt.Sprintf("the choices of actor %d depend on the order of the workers", id))
			return
		}
	}
}

func (k *laneChecker) renamedActor(id int, to []int) int {
	l := k.l
	if lane := id - l.first; lane >= 0 && lane < l.n {
		return l.first + to[lane]
	}
	return id
}

// checkSkips tests that each skipped actor can trade places with one that the
// walk does not skip, without changing the state.
func (k *laneChecker) checkSkips(s *image, skip uint64) {
	l := k.l
	to := make([]int, l.n)
	for i := range to {
		if skip>>(l.first+i)&1 == 0 {
			continue
		}
		covered := false
		for j := 0; j < l.n && !covered; j++ {
			if skip>>(l.first+j)&1 != 0 || l.shapes[i] != l.shapes[j] {
				continue
			}
			for lane := range to {
				to[lane] = lane
			}
			to[i], to[j] = j, i
			n, ok := s.renamed(&k.images[0], k.l, to)
			covered = ok && sameImage(n, s)
		}
		if !covered {
			k.fail(fmt.Sprintf("no other actor stands for skipped actor %d", l.first+i))
			return
		}
	}
}

// checkKey tests that states with one key differ only in the order of the
// lanes. Sorting the lanes by their keys gives the same state for all of them.
func (k *laneChecker) checkKey(s *image, key []int64, known bool) {
	bufKey := k.p.key(key)
	was, seen := k.sorted[string(bufKey)]
	if known && !seen {
		return // the first one was not selected
	}
	var id string
	if !seen {
		id = string(bufKey)
	} // laneIDs reuses the key buffer
	e := &k.entry
	s.laneIDs(e, nil)
	var buf [3][64]int // no declaration has more workers
	to, free, lanes := buf[0][:len(e.ids)], buf[1][:0], buf[2][:0]
	for i := range to {
		if to[i] = i; e.pins>>i&1 == 0 {
			free, lanes = append(free, i), append(lanes, i)
		}
	}
	// Lanes whose setup data differs keep to the places of their own kind.
	shapes := k.l.shapes
	slices.SortStableFunc(free, func(a, b int) int { return cmp.Compare(shapes[a], shapes[b]) })
	slices.SortStableFunc(lanes, func(a, b int) int {
		return cmp.Or(cmp.Compare(shapes[a], shapes[b]), cmp.Compare(e.ids[a], e.ids[b]))
	})
	for i, lane := range lanes {
		to[lane] = free[i]
	}
	n, ok := s.renamed(&k.images[0], k.l, to)
	if !ok {
		k.fail(unnamed)
		return
	}
	sum := maphash.Bytes(seed, n.snapshotKey(n.lastLayout))
	if !seen {
		k.sorted[id] = sum
	} else if was != sum {
		k.fail("an earlier state differs in more than the order of the workers")
	}
}

// mirror compares the step c from s to next with the step of the renamed actor
// from the renamed state, for some ways to rename the lanes.
func (k *laneChecker) mirror(s, next *image, c Choice) {
	if k.err != nil || next.failure != "" || c.Variant > 0 {
		return // variant 0 stands for all, and the search reports next
	}
	l := k.l
	for range min(k.count, laneCheckOrders) {
		// All orders for all steps of one state can take long.
		if past(k.deadline) {
			k.err = &asymmetry{outOfTime, true}
			return
		}
		to := k.order(k.turn)
		k.turn++
		m, ok := s.renamed(&k.images[0], k.l, to)
		if !ok {
			k.fail(unnamed)
			return
		}
		d, n := c, 1
		if c.Actor < 0 {
			if m.delay() != s.delay() {
				k.fail("the clock depends on the order of the workers")
				return
			}
		} else {
			d.Actor = k.renamedActor(c.Actor, to)
			_, n = s.offer(c.Actor)
			if _, count := m.offer(d.Actor); count != n {
				k.fail(fmt.Sprintf("actor %d has %d choices, but %d as actor %d", c.Actor, n, count, d.Actor))
				return
			}
		}
		if k.match(s, m, next, c, d, n, to); k.err != nil {
			if k.err.cut {
				return
			}
			i := 0
			for to[i] == i {
				i++
			}
			k.err.what = fmt.Sprintf("the last step %s after actor %d takes the place of actor %d", k.err.what, l.first+i, l.first+to[i])
			return
		}
	}
}

// match compares the n variants of the step c from s with those of d from m,
// which has the lanes renamed by to. A variant that chooses a worker leads to
// the state of another one, so any order will do.
func (k *laneChecker) match(s, m, next *image, c, d Choice, n int, to []int) {
	// A single choice can be wider than a bounded search will ever
	// explore. Fall back to the full search if we cannot test the set.
	if n > sampleFloor {
		k.fail("has too many variants to test for symmetry")
		return
	}
	want, got := &k.steps[0], &k.steps[1]
	// Each successor must occur on both sides. Several variants may
	// lead to it, and their multiplicities need not agree.
	seen := map[string]uint8{}
	named := true
	var failure string
	for v := range n {
		if past(k.deadline) {
			k.err = &asymmetry{outOfTime, true}
			return
		}
		if d.Variant = v; !k.step(got, m, d) {
			k.fail("exceeds what the model supports")
			return
		}
		from := next
		if n > 1 {
			from = &k.images[1]
			if c.Variant = v; !k.step(from, s, c) || from.failure != "" {
				return // the search reports a failure of its own
			}
		}
		_, ok := from.renamed(want, k.l, to)
		named = named && ok
		if failure == "" {
			failure = got.failure
		}
		if n > 1 && named && failure == "" {
			seen[string(want.snapshotKey(want.lastLayout))] |= 1
			seen[string(got.snapshotKey(got.lastLayout))] |= 2
		}
	}
	switch {
	case failure != "":
		k.fail(fmt.Sprintf("fails with %q", failure))
	case !named:
		k.fail(unnamed)
	case n == 1:
		if !sameImage(want, got) {
			k.fail("leads to another state")
		}
	default:
		for _, sides := range seen {
			if sides != 3 {
				k.fail("leads to another state")
				return
			}
		}
	}
}

// step takes the step c from s in the storage of n. It returns false if the
// model does not support the step.
func (k *laneChecker) step(n, s *image, c Choice) bool {
	k.work.fork(n, s)
	if c.Actor >= 0 {
		k.work.restore(&n.actors[c.Actor])
	}
	n.stepBase = n.size
	n.advanceWith(c, &k.work)
	n.seal()
	return !n.limited
}

func (k *laneChecker) fail(what string) { k.err = &asymmetry{what: what} }

// sameImage compares two sealed images of one program. TestSameImage lists the
// fields that it leaves out.
func sameImage(a, b *image) bool {
	if a.now != b.now || a.size != b.size || a.lastLayout != b.lastLayout || a.failure != b.failure || a.panicType != b.panicType ||
		a.misused != b.misused || a.limited != b.limited || a.violation != b.violation ||
		a.first != b.first || a.root != b.root || a.shift != b.shift || !slices.Equal(a.flat, b.flat) || !slices.Equal(a.timers, b.timers) {
		return false
	}
	return slices.EqualFunc(a.actors, b.actors, func(x, y thread) bool { return x.key() == y.key() })
}

// renaming gives each lane the place of another one. lanes keeps every renaming
// that it made with its buffers, since a check needs the same few many times.
type renaming struct {
	// apply returns the state in which lane to[i] has the place of lane i. It
	// reports false if the state holds something that belongs to a lane and
	// that it cannot assign to another one. The result uses the storage of n.
	apply  func(s, n *image) (*image, bool)
	frames map[laneStack]renamedThread
}

// laneStack identifies a suspended stack and its actor, and renamedThread is
// the stack with the names that follow from it.
type laneStack struct {
	frame int64
	id    int
}

type renamedThread struct {
	frame  int64
	frames []frame
	stack  []int64
	ok     bool
}

// renamed applies the renaming for an order of the lanes.
func (s *image) renamed(n *image, l *lanes, to []int) (*image, bool) {
	if l.swaps != nil {
		// Each swap has its own frame cache. All of them read the order
		// from the same slice, which stays put through a whole check.
		i := to[0]
		if l.swaps[i] == nil {
			l.swaps[i] = l.newRenaming(l.swap)
		}
		return l.swaps[i].apply(s, n)
	}
	var buf [2 * 64]byte // two bytes per lane
	key := buf[:0]
	for _, i := range to {
		key = append(key, byte(i), byte(i>>8))
	}
	r, ok := l.renamings[string(key)]
	if !ok {
		r = l.newRenaming(slices.Clone(to))
		l.renamings[string(key)] = r
	}
	return r.apply(s, n)
}

func (l *lanes) newRenaming(to []int) *renaming {
	r := &renaming{frames: map[laneStack]renamedThread{}}
	ok := true
	address := func(addr, size int64) int64 {
		if addr > actorRef {
			if i := addr - actorRef - 1 - int64(l.first); i >= 0 && i < int64(l.n) {
				return addr + int64(to[i]) - i
			}
			return addr
		}
		if addr <= 0 || addr >= int64(len(l.names)) {
			return addr
		}
		for i, c := range l.captures {
			if c != 0 && c == addr {
				return l.captures[to[i]]
			}
		}
		for _, c := range l.columns {
			if at := addr - c.base; at >= 0 && at < int64(l.n)*c.size {
				i := at / c.size
				last := (at + max(size, 1) - 1) / c.size
				if last == i {
					return addr + (int64(to[i])-i)*c.size
				}
				// The first lanes of a table keep their place as a set.
				for k := i; k <= last && k < int64(l.n); k++ {
					if j := int64(to[k]); j < i || j > last {
						ok = false
					}
				}
				return addr
			}
		}
		set := l.names[addr]
		for i := range l.n {
			if set>>i&1 == 0 || to[i] == i {
				continue
			}
			if place := l.place[addr]; set == 1<<i && place != 0 {
				if own := l.own[to[i]]; place <= int64(len(own)) {
					return own[place-1].addr
				}
			}
			if at, found := l.partner(addr, to); found {
				return at.addr
			}
			if set != l.all {
				ok = false
			}
		}
		return addr
	}
	g := &collector{visit: address}
	index := func(x int64) int64 {
		if x >= 0 && x < int64(l.n) {
			return int64(to[x])
		}
		return x
	}
	// other gives the number that stands for the renamed lanes of x.
	other := func(lanes map[int64]laneSet, x int64) int64 {
		var set laneSet
		for i, j := range to {
			set |= lanes[x] >> i & 1 << j
		}
		if set == lanes[x] {
			return x // also for a number that names no lane
		}
		found := 0
		for n, named := range lanes {
			if named == set {
				x = n
				found++
			}
		}
		ok = ok && found == 1
		return x
	}
	// behindWords holds the numbers to replace in the moving heap.
	var behindWords []cell
	var follow func(x int64, w indexNumber) int64
	follow = func(x int64, w indexNumber) int64 {
		if len(w.path) == 0 {
			return other(w.lanes, x)
		}
		step := w.path[0]
		w.path = w.path[1:]
		switch at := x + step.at; {
		case x <= 0: // no struct or pointer yet
		case step.in == inStruct:
			words := slices.Clone(g.values[x])
			words[step.at] = follow(words[step.at], w)
			return g.pack(words...)
		case at >= stackBase:
			// The locals of the frame follow below.
		case at >= g.fixedEnd: // address renames setup words
			behindWords = append(behindWords, cell{at, follow(g.load(at), w)})
		}
		return x
	}
	number := func(role *laneRole, x int64) int64 {
		if role.choice {
			return index(x) // a choice counts from zero, whatever its type
		}
		for _, w := range role.numbers {
			x = follow(x, w)
		}
		return x
	}
	g.captured = func(fn *ssa.Function, i int, x int64) int64 {
		if role := l.captured[fn][i]; role != nil {
			return number(role, x)
		}
		return x
	}
	rename := func(t *thread) {
		for _, f := range t.frames {
			roles := l.roles[f.fn]
			for _, i := range f.keep[f.pc].slots {
				x := f.regs[i]
				role := roles[i]
				switch {
				case role != nil:
					f.regs[i] = number(role, x)
				case l.id != nil && types.Identical(f.types[i], l.id):
					f.regs[i] = l.idBase + index(x-l.idBase)
				}
			}
			if len(f.locals) == 0 {
				continue
			}
			for pc, ins := range f.code {
				x, ok := ins.(*ssa.Alloc)
				if !ok || x.Heap || roles[f.slots[x]] == nil {
					continue
				}
				base := int64(f.base) + f.ops[pc].offset
				if !slices.ContainsFunc(f.locals, func(o object) bool { return o.base == base }) {
					continue
				}
				for _, w := range roles[f.slots[x]].numbers {
					if len(w.path) > 0 && w.path[0].in == behind {
						at := base + w.path[0].at
						w.path = w.path[1:]
						t.stack[at] = follow(t.stack[at], w)
					}
				}
			}
		}
		g.continuation(t)
	}
	// words holds the address of each word of the first lane.
	var words []int64
	for _, c := range l.columns {
		for k := range c.size {
			words = append(words, c.base+k)
		}
	}
	r.apply = func(s, n *image) (*image, bool) {
		ok, behindWords = true, behindWords[:0]
		g.image, g.traceBuffers = s, &s.trace
		// The source can be part of a checker that dies with this search.
		defer func() { g.image, g.traceBuffers = nil, nil }()
		// Words of a page that no step changed hold what setup left there,
		// which is what the renamed state has in the place of each.
		touched := s.touchedPages(l.touched)
		l.touched = touched
		actors, timers, flat := n.actors[:0], n.timers[:0], n.flat[:0]
		*n = *s
		n.objects = slices.Clip(s.objects)
		n.actors, n.timers = append(actors, s.actors...), append(timers, s.timers...)
		if s.flat != nil {
			n.flat = append(flat, s.flat...)
		}
		for i := range s.actors {
			t := s.actors[i]
			if t.frameID != 0 {
				k := laneStack{t.frameID, i}
				own, known := r.frames[k]
				if !known {
					all := ok
					ok = true
					local := (thread{started: t.started, builtin: t.builtin, removing: t.removing, frameID: t.frameID, wake: t.wake, frames: t.frames, stack: t.stack, gate: t.gate, stopsTimer: t.stopsTimer, variants: t.variants}).clone()
					found := len(behindWords)
					rename(&local)
					s.save(&local)
					own = renamedThread{local.frameID, local.frames, local.stack, ok}
					if len(behindWords) == found {
						r.frames[k] = own // depends on nothing but the frame
						// Group checkers own their renamings for one search.
						if l == s.indexed {
							s.retained += 64
						}
					}
					ok = all
				}
				ok = ok && own.ok
				t.frameID, t.frames, t.stack = own.frame, own.frames, own.stack
				if t.mutex|t.cond|t.signal|t.join|t.held != 0 {
					g.waits(&t)
				}
			}
			if j := i - l.first; j >= 0 && j < l.n {
				n.actors[l.first+to[j]] = t
			} else {
				n.actors[i] = t
			}
		}
		set := func(addr, x int64) {
			if n.load(addr) != x {
				n.store(addr, x)
			}
		}
		for i, j := range to {
			for _, c := range l.columns {
				for k := range c.size {
					set(c.base+int64(j)*c.size+k, s.load(c.base+int64(i)*c.size+k))
				}
			}
			for at, c := range l.slots[i] {
				column := l.columns[0]
				for _, col := range l.columns {
					if b := words[c.addr]; b >= col.base && b < col.base+col.size {
						column = col
					}
				}
				from, dst := words[c.addr]+int64(i)*column.size, words[c.addr]+int64(j)*column.size
				x := s.load(from)
				if x == c.initial && at < len(l.slots[j]) {
					x = l.slots[j][at].initial
				} else {
					x = g.word(c.kind, c.typ, x)
				}
				set(dst, x)
			}
			// The data of a lane that keeps its place can refer to one that moves.
			if len(l.own[i]) != len(l.own[j]) || len(l.timers[i]) != len(l.timers[j]) {
				return nil, false
			}
			for k, w := range l.own[i] {
				if !touched[w.addr>>pageShift] && !touched[l.own[j][k].addr>>pageShift] {
					continue
				}
				x := s.load(w.addr)
				if x == w.initial {
					x = l.own[j][k].initial
				} else if w.typ != nil {
					x = g.word(w.kind, w.typ, x)
				}
				set(l.own[j][k].addr, x)
			}
			for k, tm := range l.timers[i] {
				from, dst := s.timers[tm.index], &n.timers[l.timers[j][k].index]
				dst.due, dst.period = from.due, from.period
			}
		}
		for _, words := range l.partners {
			for _, w := range words {
				if l.scratchOwn[w.addr] != 0 {
					continue // no step reads what is there
				}
				at, _ := l.partner(w.addr, to)
				if !touched[w.addr>>pageShift] && !touched[at.addr>>pageShift] {
					continue
				}
				x := s.load(w.addr)
				if x == w.initial {
					x = at.initial
				} else if w.typ != nil {
					x = g.word(w.kind, w.typ, x)
				}
				set(at.addr, x)
			}
		}
		for _, w := range l.tied {
			if !touched[w.addr>>pageShift] {
				continue
			}
			if _, found := l.partner(w.addr, to); !found {
				ok = ok && (s.load(w.addr) == w.initial || fixes(to, l.names[w.addr]))
			}
		}
		for _, cells := range l.cellPages {
			if !touched[cells[0].addr>>pageShift] {
				continue
			}
			for _, c := range cells {
				x := s.load(c.addr)
				if _, found := l.partner(c.addr, to); found || x == c.initial || l.place[c.addr] != 0 {
					continue
				}
				if b, isBacking := c.typ.(*backing); isBacking && b.kind == mapStorage {
					y, sure := s.renameMap(b, c.initial, x, to, g)
					ok = ok && sure
					set(c.addr, y)
					continue
				}
				// The code can have replaced the entry of a certain position or that
				// of a certain lane.
				ok = ok && fixes(to, c.lanes)
				set(c.addr, g.word(c.kind, c.typ, x))
			}
		}
		for _, obj := range s.objects {
			if b, isBacking := obj.elem.(*backing); isBacking {
				b.cells(obj.size, func(j int64, t types.Type) {
					set(obj.base+j, g.word(g.wordKind(t), t, s.load(obj.base+j)))
				})
			} else if layout := g.traceLayout(obj.elem); len(layout.cells) > 0 {
				for at := obj.base; at < obj.base+obj.size; at += layout.stride {
					for _, c := range layout.cells {
						set(at+c.addr, g.word(c.kind, c.typ, s.load(at+c.addr)))
					}
				}
			}
		}
		for i := len(l.setupTimers); i < len(s.timers); i++ {
			tm := &n.timers[i]
			tm.callback, tm.handle, tm.ctx = g.closure(tm.callback), g.address(tm.handle), g.address(tm.ctx)
		}
		for _, w := range behindWords {
			set(w.addr, w.value)
		}
		if s.contextRoot != 0 {
			n.relinkContexts(s, address)
		}
		if !ok {
			return nil, false
		}
		n.closed, n.heapTouched = false, true
		n.seal()
		return n, true
	}
	return r
}

// touchedPages marks the pages of the setup words that differ from those of the
// initial state. It marks all pages of a state that has no page table.
func (s *image) touchedPages(out []bool) []bool {
	out = slices.Grow(out[:0], int(s.fixedEnd>>pageShift)+1)[:s.fixedEnd>>pageShift+1]
	first := s.view(0)
	if s.flat != nil || first.flat != nil || s.writes != nil || s.shift != first.shift {
		for i := range out {
			out[i] = true
		}
		return out
	}
	clear(out)
	out[0] = s.first != first.first
	var walk func(a, b, at, shift int64)
	walk = func(a, b, at, shift int64) {
		switch {
		case a == b || at >= int64(len(out)):
		case shift == 0:
			out[at] = out[at] || at > 0
		default:
			x, y := s.blocks.at(a), s.blocks.at(b)
			for i := range x {
				walk(x[i], y[i], at<<pageShift|int64(i), shift-pageShift)
			}
		}
	}
	walk(s.root, first.root, 0, int64(s.shift))
	return out
}

// partner returns the word that takes the place of a setup word if to renames
// the lanes.
func (l *lanes) partner(addr int64, to []int) (laneWord, bool) {
	at, ok := l.partnerAt[addr]
	if !ok {
		return laneWord{}, false
	}
	return l.partners[to[at.lane]][at.index], true
}

// findPartners pairs the setup words that belong to one lane each but that no
// key compares, like a field of the record of a lane. Lanes with the same number
// and types of such words pair them by address. laneChecker may choose any
// pairing, since its argument holds for every way to rename that passes the
// tests. A bad choice only fails them.
func (l *lanes) findPartners() {
	l.partners, l.partnerAt = make([][]laneWord, l.n), map[int64]partnerWord{}
	words := map[int64]laneWord{}
	owner := map[int64]laneSet{}
	for _, w := range l.tied {
		words[w.addr], owner[w.addr] = w, l.names[w.addr]
	}
	for _, c := range l.cells {
		b, isBacking := c.typ.(*backing)
		if l.place[c.addr] != 0 || isBacking && b.kind == mapStorage {
			delete(words, c.addr)
			continue
		}
		words[c.addr] = laneWord{c.rootCell, c.initial}
		if owner[c.addr] == 0 {
			owner[c.addr] = c.lanes
		}
	}
	l.pair(words, owner)
	// The contents of a Scratch slice do not matter, but its addresses do.
	words = map[int64]laneWord{}
	for addr := range l.scratchOwn {
		words[addr] = laneWord{rootCell: rootCell{addr: addr}}
	}
	l.pair(words, l.scratchOwn)
}

// pair adds the words that belong to one lane each to partners.
func (l *lanes) pair(words map[int64]laneWord, owner map[int64]laneSet) {
	lists := make([][]laneWord, l.n)
	for _, addr := range slices.Sorted(maps.Keys(words)) {
		if set := owner[addr]; bits.OnesCount64(uint64(set)) == 1 {
			lane := bits.TrailingZeros64(uint64(set))
			lists[lane] = append(lists[lane], words[addr])
		}
	}
	for _, other := range lists[1:] {
		if !slices.EqualFunc(lists[0], other, func(a, b laneWord) bool {
			return a.kind == b.kind && (a.typ == nil) == (b.typ == nil) && (a.typ == nil || types.Identical(a.typ, b.typ))
		}) {
			return
		}
	}
	for lane, list := range lists {
		for i, w := range list {
			l.partnerAt[w.addr] = partnerWord{lane, len(l.partners[lane]) + i}
		}
		l.partners[lane] = append(l.partners[lane], list...)
	}
}

// fixes reports whether to keeps the place of all lanes in set.
func fixes(to []int, set laneSet) bool {
	for i, j := range to {
		if set>>i&1 != 0 && i != j {
			return false
		}
	}
	return true
}

// renameMap renames the entries of a setup map that setup did not store. The
// others name the lanes by position, like a table does. It is not sure if an
// entry of a lane that moves is gone.
func (s *image) renameMap(b *backing, before, x int64, to []int, g *collector) (int64, bool) {
	entry := func(e [2]int64) [2]int64 {
		if b.key != nil {
			e[0] = g.word(g.wordKind(b.key), b.key, e[0])
		}
		return [2]int64{e[0], g.value(b.elem, e[1])}
	}
	gone := map[[2]int64]bool{}
	for old := s.values[before]; len(old) > 0; old = old[2:] {
		gone[[2]int64{old[0], old[1]}] = true
	}
	orig := s.values[x]
	var pairs []int64
	for i := 0; i < len(orig); i += 2 {
		e := [2]int64{orig[i], orig[i+1]}
		if gone[e] {
			delete(gone, e)
			continue
		}
		if next := entry(e); next != e {
			if pairs == nil {
				pairs = slices.Clone(orig)
			}
			pairs[i], pairs[i+1] = next[0], next[1]
		}
	}
	for e := range gone {
		if entry(e) != e {
			return 0, false
		}
	}
	if pairs == nil {
		return x, true
	}
	return s.pack(pairs...), true
}

// relinkContexts lists the live contexts of s under their new names. The list
// has the order of creation, which is the order of the addresses for those
// of setup.
func (n *image) relinkContexts(s *image, address visitor) {
	var live []int64
	for a := s.load(s.contextRoot); a != 0; a = s.load(a + ctxNext) {
		live = append(live, address(a, 1))
	}
	setup := 0
	for setup < len(live) && live[setup] < s.fixedEnd {
		setup++
	}
	slices.Sort(live[:setup])
	for _, objects := range [][]object{s.fixed, s.objects} {
		for _, obj := range objects {
			if b, ok := obj.elem.(*backing); ok && b.kind == contextStorage {
				n.store(obj.base+ctxNext, 0)
			}
		}
	}
	link := s.contextRoot
	var tail int64
	for _, a := range live {
		tail = a
		n.store(link, a)
		link = a + ctxNext
	}
	n.store(link, 0)
	n.store(s.contextTail, tail)
}
