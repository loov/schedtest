package schedtest

import (
	"fmt"
	"go/types"
	"math/bits"
	"slices"
	"time"

	"golang.org/x/tools/go/ssa"

	"github.com/loov/schedtest/internal/symcheck"
)

// lanes describes the actors, private slice elements and shared words in an
// indexed group.
type lanes struct {
	inferred string
	shared   []object // contiguous spans outside columns and scratch
	captures []int64
	first, n int
	id       types.Type
	idBase   int64
	columns  []object
	frames   map[[2]int64]laneFrame
	classes  map[string]ModelState
	laneRefs
	// reslices tells that a worker can extend a slice from setup, and spare that
	// a reference to a slice covers its capacity for this reason.
	reslices, spare bool
}

// lanes associates a group of actors with their per-actor slices during setup.
func (v *Executor) lanes(args []ssa.Value) {
	first := int(v.eval(args[1]))
	base, n, _, _ := v.slice(args[2])
	v.declareColumn(first, base, n, args[2].Type().Underlying().(*types.Slice).Elem())
}

// declareColumn records the layout of one slice with an element per lane.
func (v *Executor) declareColumn(first int, base, n int64, elem types.Type) {
	size := sliceStride(elem)
	if n < 2 {
		panic(fmt.Sprintf("Lanes needs at least two elements, got %d", n))
	}
	if first < 0 || first > len(v.actors)-int(n) {
		panic(fmt.Sprintf("Lanes actors %d..%d are outside the %d registered actors", first, first+int(n)-1, len(v.actors)))
	}
	l := v.indexed
	if l == nil {
		l = &lanes{first: first, n: int(n), frames: map[[2]int64]laneFrame{}, classes: map[string]ModelState{}}
		v.indexed = l
	}
	if l.first != first || l.n != int(n) {
		panic("Lanes ranges must match")
	}
	for _, col := range l.columns {
		if col.base < base+n*size && base < col.base+n*col.size {
			panic("overlapping Lanes")
		}
	}
	l.columns = append(l.columns, object{base, size, elem})
}

// findCaptures separates shared words from private storage and identifies
// actor-specific captures. It returns why symmetry is unsafe, if it is.
func (p *modelExecution) findCaptures(s *image) string {
	l := p.indexed
	for addr := int64(1); addr < s.fixedEnd; addr++ {
		private := false
		for _, c := range l.columns {
			private = private || addr >= c.base && addr < c.base+c.size*int64(l.n)
		}
		for _, c := range p.scratchRanges {
			private = private || addr >= c.base && addr < c.base+c.size
		}
		if !private {
			if n := len(l.shared); n > 0 && l.shared[n-1].base+l.shared[n-1].size == addr {
				l.shared[n-1].size++
			} else {
				l.shared = append(l.shared, object{base: addr, size: 1})
			}
		}
	}
	// Only normalize a captured index when the same free variable in
	// every closure holds that actor's position. Ordinary ints can also
	// represent counts or offsets, so leave their registers untouched.
	l.captures = make([]int64, l.n)
	first := s.actors[l.first].clone()
	if len(first.frames) != 1 {
		return ""
	}
	f := first.frames[0]
	capture := -1
	for j, free := range f.fn.FreeVars {
		ptr, ok := free.Type().(*types.Pointer)
		if !ok || !types.Identical(ptr.Elem().Underlying(), types.Typ[types.Int]) {
			continue
		}
		named, _ := ptr.Elem().(*types.Named)
		var base int64
		addrs := make([]int64, l.n)
		for i := range l.n {
			t := s.actors[l.first+i].clone()
			if len(t.frames) != 1 || t.frames[0].fn != f.fn {
				return ""
			}
			addr := t.frames[0].regs[j]
			if addr <= 0 || addr >= s.fixedEnd {
				break
			}
			// A subslice can omit a distinguished actor at the front.
			// Its members may still use absolute actor numbers.
			if i == 0 && named != nil && s.load(addr) == int64(l.first) {
				base = int64(l.first)
			}
			if s.load(addr) != base+int64(i) {
				break
			}
			addrs[i] = addr
		}
		if addrs[l.n-1] == 0 {
			continue
		}
		// A loop counter often sits next to a named index converted
		// from it. The named type states the intent, so prefer it.
		if capture >= 0 {
			if (named != nil) == (l.id != nil) {
				return fmt.Sprintf("ambiguous actor indices %s and %s", f.fn.FreeVars[capture].Name(), free.Name())
			}
			if named == nil {
				continue
			}
		}
		capture = j
		l.captures = addrs
		l.id, l.idBase = nil, 0
		if named != nil {
			l.id, l.idBase = named, base
		}
	}
	return ""
}

// laneFrame is a saved continuation relative to its lane and the other lanes it
// names.
type laneFrame struct {
	id   int64
	pins laneSet
}

// laneContinuation copies just the state identified by frameID.
// A wait can change without changing the saved frame.
func (t *thread) laneContinuation() thread {
	return (thread{
		started: t.started, builtin: t.builtin, removing: t.removing,
		frameID: t.frameID, wake: t.wake, frames: t.frames, stack: t.stack,
		gate: t.gate, stopsTimer: t.stopsTimer, variants: t.variants,
	}).clone()
}

// relative encodes a suspended frame relative to its lane so equivalent actors
// can share a key.
func (s *image) relative(t *thread, index int) laneFrame {
	if t.frameID == 0 {
		return laneFrame{}
	}
	l := s.indexed
	k := [2]int64{t.frameID, int64(index)}
	if f, ok := l.frames[k]; ok {
		return f
	}
	// The waits can change without the frame, so laneActor adds them.
	local := t.laneContinuation()
	l.loaded = false
	pins := s.actorRefs(l.first+index, &local)
	s.save(&local)
	f := laneFrame{local.frameID, pins}
	if !l.loaded {
		l.frames[k] = f
		s.retained += 32
	}
	return f
}

// laneNamer shares a collector between the wait, slots and private words
// of one lane. The callbacks capture pins, so allocate it only when a
// reference actually needs renaming.
type laneNamer struct {
	*image
	index int
	pins  *laneSet
	g     *collector
}

func (n *laneNamer) refs() *collector {
	if n.g == nil {
		n.pins = new(laneSet)
		n.g = n.naming(n.indexed.first+n.index, n.pins)
	}
	return n.g
}

// laneActor returns the identity of a lane's actor relative to its lane and
// lanes its frame names. The collector records references from waits
// separately since a wait can change without changing the frame.
func (n *laneNamer) laneActor() (actorKey, laneSet) {
	t := n.actors[n.indexed.first+n.index]
	f := n.relative(&t, n.index)
	t.frameID = f.id
	if t.mutex|t.cond|t.signal|t.join|t.held != 0 {
		n.refs().waits(&t)
	}
	return t.key(), f.pins
}

// laneKey combines a lane's continuation and private data into one identity. It
// also returns the other lanes that the lane names.
func (s *image) laneKey(index int) (int64, laneSet) {
	l := s.indexed
	var buf [24]int64
	n := laneNamer{image: s, index: index}
	key, pins := n.laneActor()
	actor := key.words()
	values := append(buf[:0], actor[:]...)
	for _, column := range l.columns {
		for j := range column.size {
			values = append(values, s.load(column.base+int64(index)*column.size+j))
		}
	}
	n.slotRefs(values[len(actor):])
	values = n.ownKey(append(values, l.shapes[index]))
	if n.pins != nil {
		pins |= *n.pins
	}
	return s.pack(values...), pins
}

// laneEntry keeps the original actor order alongside the sorted identities
// used for comparison.
type laneEntry struct {
	s     *image
	skip  uint64
	known bool
	// checked tells that laneChecker tests the steps from the state, and
	// wrong is what it found so far.
	checked bool
	wrong   *asymmetry
	shared  int64
	// lanes holds the identity of each lane by itself and the lanes it
	// names, and pins all lanes that anything names. ids adds the position
	// of each pinned lane.
	lanes  []laneFrame
	pins   laneSet
	ids    []int64
	sorted []int64
	spare  *image
	saved  thread
	actor  int
	undo   []cell
}

// unchangedLane reports whether lane i can reuse its parent's identity and the
// lanes that it names.
//
// The words and references compared here fix all of them but the numbers that
// laneRole.lanes reads through a pointer. Those cannot differ between a parent
// and its child either. laneScan refuses a variable that gets an index after any
// other use and one that gets something else later, see settle, so memory with an
// index keeps it for as long as an actor or a closure can point there. relative
// must not cache the lanes it finds this way, since other states can hold
// another object at the same address.
func (s *image) unchangedLane(parent *laneEntry, i int) bool {
	if parent.ids == nil || s.flat == nil {
		return false
	}
	l := s.indexed
	id := l.first + i
	if compareThreads(s.actors[id], parent.s.actors[id]) != 0 {
		return false
	}
	for _, col := range l.columns {
		start := col.base + int64(i)*col.size
		if !slices.Equal(s.flat[start:start+col.size], parent.s.flat[start:start+col.size]) {
			return false
		}
	}
	for _, w := range l.own[i] {
		if s.flat[w.addr] != parent.s.flat[w.addr] {
			return false
		}
	}
	for _, tm := range l.timers[i] {
		if s.timers[tm.index] != parent.s.timers[tm.index] {
			return false
		}
	}
	return true
}

// orbitKey appends the sorted lane identities and the identity of the shared
// state to keys, or returns nil when a full snapshot is needed.
func (s *image) orbitKey(e, parent *laneEntry, keys []int64) []int64 {
	if s.failure != "" {
		return nil
	}
	s.laneIDs(e, parent)
	e.skipLanes(s.indexed.first)
	e.sorted = append(e.sorted[:0], e.ids...)
	slices.Sort(e.sorted)
	return append(append(keys, e.sorted...), e.shared)
}

// skipLanes marks each lane with the identity of an earlier one.
func (e *laneEntry) skipLanes(first int) {
	for i, id := range e.ids {
		if slices.Contains(e.ids[:i], id) || symcheck.Fault == symcheck.Skip && i == 1 {
			e.skip |= 1 << (first + i)
		}
	}
}

// laneIDs identifies the shared state and each lane.
func (s *image) laneIDs(e, parent *laneEntry) {
	l := s.indexed
	shared := s.laneWords[:0]
	for i := range s.actors {
		if i < l.first || i >= l.first+l.n {
			shared = append(shared, int64(s.actorID(&s.actors[i])))
		}
	}
	shared = append(shared, s.now)
	appendWords := func(obj object) {
		n := len(shared)
		shared = slices.Grow(shared, int(obj.size))[:n+int(obj.size)]
		s.readWords(obj.base, shared[n:])
	}
	for _, span := range l.shared {
		appendWords(span)
	}
	// Treat timers and the moving heap as shared. Only declared columns
	// and actor continuations move with a lane. Object boundaries and
	// types affect how the collector follows pointers on the next step.
	if len(s.timers) > 0 || len(s.objects) > 0 {
		shared = append(shared, int64(len(s.timers)))
		for _, tm := range s.timers {
			shared = append(shared, tm.callback, tm.due, tm.handle, tm.period, tm.ctx)
		}
		for _, obj := range s.objects {
			shared = append(shared, obj.size, s.layoutID(obj.elem))
			appendWords(obj)
		}
	}
	e.shared = s.pack(shared...)
	s.laneWords = shared
	e.pins = s.sharedPins(e.shared)
	e.lanes = e.lanes[:0]
	for i := range l.n {
		var lane laneFrame
		if parent != nil && s.unchangedLane(parent, i) {
			lane = parent.lanes[i]
		} else {
			lane.id, lane.pins = s.laneKey(i)
		}
		e.lanes = append(e.lanes, lane)
		e.pins |= lane.pins
	}
	e.ids = e.ids[:0]
	for i, lane := range e.lanes {
		if e.pins>>i&1 != 0 {
			lane.id = s.pack(lane.id, int64(i))
		}
		e.ids = append(e.ids, lane.id)
	}
}

// indexedReduction installs symmetry reduction for the declared group of
// indexed actors.
func (p *modelExecution) indexedReduction(m *Machine[ModelState]) {
	l := p.indexed
	if l.n > 64 {
		m.symmetryReason = "Lanes: more than 64 workers"
		return
	}
	if reason := p.findCaptures(p.view(m.Initial)); reason != "" {
		m.symmetryReason = "Lanes: " + reason
		return
	}
	if reason := p.view(m.Initial).findLaneRefs(); reason != "" {
		m.symmetryReason = "Lanes: " + reason
		return
	}
	m.Canonical = func(id ModelState) ModelState {
		p.mu.Lock()
		defer p.mu.Unlock()
		var buf [65]int64
		key := p.key(p.view(id).orbitKey(new(laneEntry), nil, buf[:0]))
		if len(key) == 0 {
			return id
		}
		if canon, ok := l.classes[string(key)]; ok {
			return canon
		}
		p.retained += int64(len(key))
		l.classes[string(key)] = id
		return id
	}
	// The search asks about every actor of a state in turn, so keep the
	// lanes of the last state.
	var last laneEntry
	var lastState ModelState
	cached := false
	m.Representative = func(state ModelState, id int) bool {
		i := id - l.first
		if i <= 0 || i >= l.n {
			return true
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if !cached || state != lastState {
			p.view(state).laneIDs(&last, nil)
			lastState, cached = state, true
		}
		return !slices.Contains(last.ids[:i], last.ids[i])
	}

	m.symmetryReason = fmt.Sprintf("actors %d..%d, %d indexed slices, %d scratch slices", l.first, l.first+l.n-1, len(l.columns), len(p.scratchRanges))
	if l.inferred != "" {
		m.symmetryReason += ", inferred " + l.inferred
	}
	if l.captures[0] != 0 {
		m.symmetryReason += ", consecutive index captures"
	}
	if l.id != nil {
		m.symmetryReason += ", live " + l.id.String() + " registers"
	}
	if l.scan != "" {
		m.symmetryReason += ", but no states merge because code may depend on worker order (" + l.scan + ")"
	} else {
		shapes := slices.Clone(l.shapes)
		slices.Sort(shapes)
		if len(slices.Compact(shapes)) == l.n {
			m.symmetryReason += ", but no states merge because setup gave every worker different data"
		}
	}
	// The scan follows actors, helpers, checks and callbacks. Verify
	// tests the declared swaps separately from the optimized lane walk.
	m.symmetryReason += "; confirm new Lanes declarations with Verify, which checks the declared swaps but not the lane walk"
	// Representative already skips a worker with the key of an earlier one.
	// The entry order of Interchangeable would also hold back a worker
	// whose slot or captured data differs before its first step.
	m.exchange = append(m.exchange, actorRange{l.first, l.n})
	m.testSymmetry = func(deadline time.Time) func(ModelState) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.visitTest([]*laneChecker{newLaneChecker(p, l, false, deadline)})
	}
	// Linear terminal checks decode the history from a persistent snapshot.
	if p.historyAddr == 0 {
		m.bindSymmetricWalk(p.laneWalk)
	}
}

// variantID tells what one variant of a suspended operation does, apart from
// the order in which the variants are listed.
type variantID struct {
	number int // of a choice, or of the case in a channel operation
	lane   int // that the choice selects, or -1
	peer   int // the peer of a signal or transfer, or owner of a deadline, or -1
	other  int // the case of the peer
}

// variantIDs identifies the variants that actor id offers.
func (s *image) variantIDs(id int) []variantID {
	var out []variantID
	t := &s.actors[id]
	_, n := s.offer(id)
	_, work := s.clockWork(id)
	switch {
	case work != nil:
		// A lane's own deadline or timer moves with its owner. The other
		// roots stay in creation order across a lane exchange.
		shared := 0
		l := s.indexed
		for a := range work {
			v := variantID{number: shared, lane: -1, peer: -1}
			if place := l.place[a]; place != 0 && bits.OnesCount64(uint64(l.names[a])) == 1 {
				v.number = int(place)
				v.peer = l.first + bits.TrailingZeros64(uint64(l.names[a]))
			} else {
				shared++
			}
			out = append(out, v)
		}
	case t.variants == communication:
		for _, r := range s.parked(t).transfers(nil) {
			v := variantID{number: r.op.index, lane: -1, peer: -1, other: r.other.index}
			for i := range s.actors {
				if r.peer == &s.actors[i] {
					v.peer = i
				}
			}
			out = append(out, v)
		}
	case t.variants == foreignRead:
		for i := range s.readOwners(t.mutex) {
			out = append(out, variantID{lane: -1, peer: i})
		}
	case t.signal != 0:
		for i := range s.signalChoices(t.signal) {
			out = append(out, variantID{lane: -1, peer: i})
		}
	default:
		f := t.top()
		call, _ := f.code[f.pc].(*ssa.Call)
		role := s.indexed.roles[f.fn][f.slots[call]]
		lane := call != nil && role != nil && role.choice && n == s.indexed.n
		for i := range n {
			v := variantID{number: i, lane: -1, peer: -1}
			if lane {
				v.lane = i
			}
			out = append(out, v)
		}
	}
	return out
}

// swapVariants gives for each variant of actor i in state a the one of actor j in
// state b that does the same after actors left and left+1 trade places. It
// returns nil if there is none.
func (p *modelExecution) swapVariants(a, b ModelState, i, j, left int) []int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return matchVariants(p.view(a).variantIDs(i), p.view(b).variantIDs(j), left, p.indexed.first)
}

// Match by the destination of a choice. Peers move with their workers,
// so a transfer can have a different variant number after the swap.
func matchVariants(from, to []variantID, left, first int) []int {
	swap := func(x, left int) int {
		switch x {
		case left:
			return left + 1
		case left + 1:
			return left
		}
		return x
	}
	var out []int
	for _, v := range from {
		v.peer = swap(v.peer, left)
		if v.lane >= 0 {
			v.lane = swap(v.lane, left-first)
			v.number = v.lane
		}
		w := slices.Index(to, v)
		if w < 0 {
			return nil
		}
		out = append(out, w)
	}
	return out
}

// laneWalk keeps runnable images on the recursion path and interns sorted keys
// separately so back edges preserve actor numbering.
func (p *modelExecution) laneWalk() Machine[ModelState] {
	p.mu.Lock()
	defer p.mu.Unlock()
	root := p.view(0).fork(-1)
	if p.fixedEnd <= flatLimit {
		mem := make([]int64, p.fixedEnd)
		for addr := range p.fixedEnd {
			mem[addr] = root.load(addr)
		}
		root.flat = mem
	}
	var work workspace
	// Context cancellation and timer expiry write through an Executor
	// without the workspace, so the cache would not record those writes.
	if root.flat != nil && !p.guarded && !p.hasBacking && len(p.checks)+len(p.typeChecks) == 0 && !p.uncached && !p.contexts && !p.timed {
		work.cache.byEntry = make(map[entryPoint][]transition)
	}
	return p.walkFrom(root, newOrbitSet(), &work, false)
}

// walkFrom forks the current image for a worker with its own path and undo
// log. The program lock protects the shared tables, cache and bitmap.
// Forked walkers also share work, including its step buffers and conflict
// flags, so every use of work must hold p.mu.
func (p *modelExecution) walkFrom(root *image, seen *orbitSet, work *workspace, checked bool) Machine[ModelState] {
	path := []laneEntry{{s: root, checked: checked}}
	var keys [65]int64
	key := root.orbitKey(&path[0], nil, keys[:0])
	m := newModelMachine(len(root.actors))
	m.testSymmetry = func(deadline time.Time) func(ModelState) error {
		p.mu.Lock()
		defer p.mu.Unlock()
		work.check = newLaneChecker(p, p.indexed, false, deadline)
		if work.check != nil && key != nil {
			path[0].checked = work.check.arrived(key, path[0].skip, false, func() *image { return root })
		}
		return nil // Resume records the result for Check.
	}
	// Snapshots here are path depths, so they cannot serve as state IDs.
	m.stateID = nil
	// Every cached write first runs through Store on a cache miss.
	// Group corresponding lane fields so renaming actors cannot
	// hide a write to an input of an earlier reduction.
	l := p.indexed
	m.startTogether = func() bool {
		if work.cache.byEntry == nil || root.delay() != 0 || len(root.timers) != 0 || len(root.actors) > 64 {
			return false
		}
		work.starts = make([]bool, len(root.flat))
		work.changed = make([]bool, len(root.flat))
		work.owner = make([]int, len(root.flat))
		work.group = make([]int64, len(root.flat))
		for addr := range work.group {
			work.group[addr] = int64(addr)
		}
		for _, col := range l.columns {
			for i := range l.n {
				for j := range col.size {
					addr := col.base + int64(i)*col.size + j
					work.owner[addr] = l.first + i + 1
					work.group[addr] = col.base + j
				}
			}
		}
		return true
	}
	m.startConflict = func() bool { return work.conflict }
	m.forkWalk = func(d ModelState) Machine[ModelState] {
		p.mu.Lock()
		defer p.mu.Unlock()
		next := new(image)
		work.fork(next, path[d].s)
		return p.walkFrom(next, seen, work, path[d].checked)
	}
	m.leave = func(d ModelState) {
		e := &path[d]
		if e.spare == nil {
			return
		}
		e.s.actors[e.actor] = e.saved
		for _, c := range e.undo {
			e.s.flat[c.addr] = c.value
		}
		e.s, e.spare = e.spare, nil
	}
	m.Resume = func(d ModelState, c Choice) ModelState {
		p.mu.Lock()
		defer p.mu.Unlock()
		if int(d)+1 == len(path) {
			path = append(path, laneEntry{s: new(image)})
		}
		e := &path[d+1]
		e.skip = 0
		n := e.s
		prev := &path[d]
		tr, k := work.lookup(prev.s, c)
		index := c.Actor - p.indexed.first
		effect := tr.effectFor(prev, index)
		if effect != nil && effect.matches(prev, index) {
			if prev.checked {
				work.fork(n, prev.s)
				tr.apply(n, c.Actor)
				work.check.mirror(prev.s, n, c)
			}
			e.replay(prev, tr, effect, c.Actor, seen)
			if k := work.check; k != nil {
				e.checked = k.arrived(append(e.sorted, e.shared), e.skip, e.known, func() *image {
					if e.known {
						work.fork(n, prev.s)
						tr.apply(n, c.Actor)
					}
					return e.s
				})
				e.wrong = k.err
			}
			if work.starts != nil && !e.known {
				work.preferLocal(e, c.Actor)
			}
			return d + 1
		}
		work.fork(n, prev.s)
		var layout int64
		work.saved = false
		if tr != nil {
			tr.apply(n, c.Actor)
		} else {
			work.actor = c.Actor + 1
			layout = work.step(n, prev.s, c, k)
			if work.starts != nil && (c.Actor < 0 || len(n.timers) > 0) {
				work.conflict = true
			}
			if work.starts != nil && int(d) < l.n {
				if work.record == nil || n.failure != "" || n.actors[c.Actor].mutex == 0 || n.actors[c.Actor].gate != "lock" || len(n.objects) != 0 || !slices.Equal(n.flat, prev.s.flat) {
					work.conflict = true
				} else {
					for _, addr := range work.record.touched {
						if addr >= int64(len(work.starts)) {
							work.conflict = true
							break
						}
						work.starts[work.group[addr]] = true
						work.owner[addr] = 0
					}
				}
			}
		}
		key := n.orbitKey(e, prev, keys[:0])
		if key == nil {
			e.ids = nil
			e.known = seen.snapshot(append([]byte{0}, n.snapshotKey(layout)...))
		} else {
			// With a pinned lane in either state, other lanes decide
			// whether the lanes named by this step stay pinned.
			if effect != nil && e.pins == 0 {
				*effect = laneEffect{prev.shared, prev.lane(index), e.shared, e.lane(index)}
			}
			e.known = seen.visit(p, key)
		}
		if k := work.check; k != nil {
			e.checked = key != nil && k.arrived(key, e.skip, e.known, func() *image { return n })
			// Test a new step in any state. The renamed one may read other
			// words, so that is not enough for all states with its inputs.
			if work.saved || prev.checked {
				k.mirror(prev.s, n, c)
			}
			e.wrong = k.err
		}
		return d + 1
	}
	m.seenOnResume = func(d ModelState) bool { return path[d].known }
	m.Representative = func(d ModelState, i int) bool {
		if work.starts != nil && int(d) < l.n {
			return i == l.first+int(d)
		}
		return path[d].skip&(1<<i) == 0
	}
	m.Offer = func(d ModelState, i int) (string, int) {
		s := path[d].s
		if s.flat == nil || p.guarded || p.hasBacking {
			p.mu.Lock()
			defer p.mu.Unlock()
		}
		return s.offer(i)
	}
	// Machine.Check promises to run on known states too. This walk is
	// used only while Check is the model's own state predicate, which
	// already passed for an equivalent state, so known states skip it.
	m.Check = func(d ModelState) error {
		if work.conflict {
			return fmt.Errorf("actor entry depends on mutable state")
		}
		if err := path[d].wrong; err != nil {
			return err
		}
		if path[d].known {
			return nil
		}
		return path[d].s.checkError()
	}
	m.Terminal = func(d ModelState) error {
		// Deadlock checks read shared pages and interned sets of held locks.
		p.mu.Lock()
		defer p.mu.Unlock()
		return path[d].s.terminal()
	}
	m.storage = func() (int64, int64, int64) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.retained, seen.bytes, work.cache.payload
	}
	m.StorageBytes = func() int64 { a, b, c := m.storage(); return a + b + c }
	if p.timed {
		m.Delay = func(d ModelState) time.Duration {
			// A paged heap refers to the shared page table. Checking
			// ticker receivers may also inspect saved continuations.
			s := path[d].s
			if s.flat == nil || p.guarded || p.hasBacking {
				p.mu.Lock()
				defer p.mu.Unlock()
			}
			return s.delay()
		}
	}
	return m
}

// lane returns the saved identity of a lane, or zero outside the group.
func (e *laneEntry) lane(index int) int64 {
	if index < 0 || index >= len(e.ids) {
		return 0
	}
	return e.ids[index]
}

// effectFor finds a cached successor whose inputs still match this lane.
func (tr *transition) effectFor(prev *laneEntry, index int) *laneEffect {
	if tr == nil || !tr.local || prev.ids == nil || prev.pins != 0 {
		return nil
	}
	// After checking every input, a lane-only write gives the same
	// successor lane even when unrelated shared data changed.
	if tr.private {
		effect := &tr.effect[0]
		if effect.lane == prev.lane(index) {
			effect.shared, effect.nextShared = prev.shared, prev.shared
		}
		return effect
	}
	return &tr.effect[(prev.shared^prev.lane(index))%int64(len(tr.effect))]
}

// matches checks the shared state and the selected lane against a cached step.
func (effect *laneEffect) matches(prev *laneEntry, index int) bool {
	return effect.shared == prev.shared && effect.lane == prev.lane(index)
}

// replay materializes a cached thread and its writes only when the search
// descends into a new state.
func (e *laneEntry) replay(prev *laneEntry, tr *transition, effect *laneEffect, actor int, seen *orbitSet) {
	p := prev.s.modelExecution
	e.sorted = slices.Grow(e.sorted[:0], len(prev.sorted)+1)
	e.sorted = append(e.sorted, prev.sorted...)
	if effect.lane != effect.nextLane {
		replaceSorted(e.sorted, effect.lane, effect.nextLane)
	}
	e.shared = effect.nextShared
	e.known = seen.visit(p, append(e.sorted, e.shared))
	if e.known {
		return
	}
	// Neither state pins a lane.
	e.pins = 0
	e.ids = append(e.ids[:0], prev.ids...)
	e.lanes = append(e.lanes[:0], prev.lanes...)
	if effect.lane != 0 {
		index := actor - p.indexed.first
		e.ids[index], e.lanes[index] = effect.nextLane, laneFrame{id: effect.nextLane}
	}
	// The parent cannot run while this branch is active. Borrow its
	// image until Leave and save just the overwritten cells and actor.
	e.spare, e.s = e.s, prev.s
	e.actor, e.saved = actor, e.s.actors[actor]
	e.undo = e.undo[:0]
	for _, c := range tr.writes {
		e.undo = append(e.undo, cell{c.addr, e.s.flat[c.addr]})
	}
	tr.apply(e.s, actor)
	e.skipLanes(p.indexed.first)
}

// replaceSorted moves one changed key through the sorted slice, preserving
// duplicates.
func replaceSorted(ids []int64, old, next int64) {
	i, _ := slices.BinarySearch(ids, old)
	for i > 0 && ids[i-1] > next {
		ids[i] = ids[i-1]
		i--
	}
	for i+1 < len(ids) && ids[i+1] < next {
		ids[i] = ids[i+1]
		i++
	}
	ids[i] = next
}

// preferLocal favors a read-only step that returns to the same mutex when no
// other actor can change its inputs. A conflicting write restarts the search.
// Requiring the sorted key to increase rules out cycles of forced steps.
func (w *workspace) preferLocal(e *laneEntry, actor int) {
	s := e.s
	index := actor - s.indexed.first
	if index < 0 || index >= len(e.ids) {
		return
	}
	t := &s.actors[actor]
	if t.mutex == 0 || t.cond != 0 || t.gate != "lock" || s.flat[t.mutex] != 0 {
		return
	}
	tr, _ := w.lookup(s, Choice{Actor: actor})
	if tr == nil || len(tr.writes) != 0 || tr.next.mutex != t.mutex || tr.next.gate != "lock" || tr.next.cond != 0 {
		return
	}
	effect := tr.effectFor(e, index)
	if effect == nil || !effect.matches(e, index) || effect.nextLane <= effect.lane {
		return
	}
	for _, c := range tr.inputs {
		if c.addr != t.mutex && (w.changed[w.group[c.addr]] || w.owner[c.addr] != 0 && w.owner[c.addr] != actor+1) {
			return
		}
	}
	for _, c := range tr.inputs {
		if c.addr != t.mutex {
			w.starts[w.group[c.addr]] = true
		}
	}
	e.skip = ^(uint64(1) << actor)
}
