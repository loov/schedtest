package modeltest

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// laneProgram encodes a scenario that treats its workers alike. Each worker
// runs the operations in Ops, see laneWorld.work. The reader fails if it
// computes Want, so comparing results over all values of Want compares the
// outcomes that two searches reach.
type laneProgram struct {
	Ops  [2]uint8
	Want uint8
	// Joined runs both operations in one critical section.
	Joined bool
	// Reader selects what the reader keeps across a step, see laneReaders.
	Reader uint8
	// Lock adds an actor that breaks the declared lock order on one of two
	// branches that lead to the same step.
	Lock bool
}

const (
	laneOps   = 17 // from 11 on they share a reference to a lane
	laneWants = 9
)

// laneReaders names the ways the reader keeps something across a step.
const (
	readAtOnce = iota
	readTotal
	readQueue
	readSlot
	readRecord
	laneReaders
)

type laneSlot struct {
	v     int
	self  *laneSlot
	mu    sync.Mutex
	actor *schedtest.Actor
}

// laneRecord is a setup object that belongs to one worker.
type laneRecord struct{ slot *laneSlot }

// laneStats is storage of one worker that Lanes does not declare.
type laneStats struct{ v int }

// laneQueue leads to every slot, although it points at one of them as well.
type laneQueue struct {
	slots  []laneSlot
	leader *laneSlot
}

type laneWorld struct {
	mu          sync.Mutex
	slots       []laneSlot
	total, done int

	owner *laneSlot
	list  []laneSlot
	each  func() *laneSlot
	rec   *laneRecord

	recs    []*laneRecord
	stats   []*laneStats
	byName  map[string]*laneSlot
	queue   *laneQueue
	current *laneQueue
	actor   *schedtest.Actor
	best    *laneStats
	// tally combines each slot with the statistics of its worker. It is nil
	// unless an operation uses them, since nothing else shows whose they are.
	tally func() int
	// first returns the value of the slot that list, each or rec leads to. It
	// is nil as well unless an operation sets one of them, since the scan does
	// not know that they lead to the same slot wherever it is.
	first func() int
}

// pause releases the lock for one step.
func (w *laneWorld) pause(a *schedtest.Actor) {
	w.mu.Unlock()
	a.Step("pause")
	w.mu.Lock()
}

// laneOwn is the setup data of one worker. Its parts are nil unless an
// operation needs them, because their address alone keeps the workers apart.
type laneOwn struct {
	rec   *laneRecord
	stats *laneStats
}

// work runs one operation of worker id.
func (w *laneWorld) work(a *schedtest.Actor, op uint8, id worker, set laneOwn) {
	switch op {
	case 0:
		w.slots[id].v = 1 + a.Choose("value", 2)
	case 1:
		w.total += w.slots[id].v
	case 2:
		own := &w.slots[id]
		w.pause(a)
		own.v++
	case 3:
		// The closure moves own to an object of its own.
		own := &w.slots[id]
		add := func() { own.v++ }
		w.pause(a)
		add()
	case 4:
		w.slots[id].self = &w.slots[id]
		w.pause(a)
		w.slots[id].self.v++
	case 5:
		for i := range w.slots {
			w.slots[i].v++
		}
	case 6:
		own := w.slots[id : id+1 : id+1]
		w.mu.Unlock()
		w.slots[id].mu.Lock()
		own[0].v += 2
		w.slots[id].mu.Unlock()
		w.mu.Lock()
	case 7:
		set.rec.slot.v += w.total
	case 8:
		// Tie the slot to the statistics, so that the search meets the
		// slots in a different order for different statistics.
		set.stats.v = 1 + a.Choose("stats", 2)
		w.slots[id].v = 1 + (w.slots[id].v+set.stats.v)%2
	case 9:
		// The other entries still name the slots as setup left them.
		w.byName["total"] = nil
	case 10:
		w.current = w.queue
	case 11:
		if w.owner == nil {
			w.owner = &w.slots[id]
		}
	case 12:
		if w.list == nil {
			w.list = w.slots[id : id+1 : id+1]
		}
	case 13:
		if w.each == nil {
			own := &w.slots[id]
			w.each = func() *laneSlot { return own }
		}
	case 14:
		if w.rec == nil {
			w.rec = set.rec
		}
	case 15:
		w.slots[id].actor = a
		if w.actor == nil {
			w.actor = a
		}
	case 16:
		if w.best == nil {
			w.best = set.stats
		}
	}
}

// leader returns the value of the slot that the shared references name, if any.
func (w *laneWorld) leader() (v int, ok bool) {
	switch {
	case w.owner != nil:
		return w.owner.v, true
	case w.list != nil || w.each != nil || w.rec != nil:
		return w.first(), true
	}
	for i := range w.slots {
		if w.actor != nil && w.slots[i].actor == w.actor {
			v += w.slots[i].v
			ok = true
		}
	}
	return v, ok
}

// read folds the final state into one of laneWants values.
func (w *laneWorld) read() int {
	n := w.slots[0].v + w.slots[1].v + w.total
	if w.tally != nil {
		n += w.tally()
	}
	if w.current != nil {
		n += len(w.current.slots)
	}
	if v, ok := w.leader(); ok {
		n = 3*n + v%3
	}
	n += len(w.byName)
	return n % laneWants
}

// run performs all operations of worker id.
func (p laneProgram) run(a *schedtest.Actor, w *laneWorld, id worker, set laneOwn) {
	w.mu.Lock()
	w.work(a, p.Ops[0], id, set)
	if !p.Joined {
		w.mu.Unlock()
		w.mu.Lock()
	}
	w.work(a, p.Ops[1], id, set)
	w.done++
	w.mu.Unlock()
}

// read fails if it computes Want. A reader that pauses also looks at states in
// which only one worker is done.
func (p laneProgram) read(a *schedtest.Actor, w *laneWorld) {
	w.mu.Lock()
	n := 0
	switch p.Reader {
	case readTotal:
		n = w.slots[0].v + w.slots[1].v
		w.pause(a)
	case readQueue:
		q := w.queue
		w.pause(a)
		n = q.slots[0].v + q.slots[1].v
	}
	p.finish(w, n)
}

// readOne is read for a reader that keeps a reference to one lane. No program
// that contains such code merges states, so the others must not.
func (p laneProgram) readOne(a *schedtest.Actor, w *laneWorld) {
	w.mu.Lock()
	n := 0
	if p.Reader == readSlot {
		first, last := &w.slots[0], w.slots[1].v
		w.pause(a)
		n = first.v + last
	} else {
		first, last := w.recs[0], w.recs[1].slot.v
		w.pause(a)
		n = first.slot.v + last
	}
	p.finish(w, n)
}

func (p laneProgram) finish(w *laneWorld, n int) {
	if (w.done == 2 || p.Reader != readAtOnce) && (n+w.done+w.read())%laneWants == int(p.Want) {
		panic("reached")
	}
	w.mu.Unlock()
}

func (p laneProgram) uses(op uint8) bool { return p.Ops[0] == op || p.Ops[1] == op }

func (p laneProgram) setup(s *schedtest.Scenario) {
	w := &laneWorld{slots: make([]laneSlot, 2)}
	if p.Lock {
		plain, first, second := new(sync.Mutex), new(account), new(ledger)
		s.Go("locks", func(a *schedtest.Actor) {
			if a.Choose("lock", 2) == 0 {
				plain.Lock()
			} else {
				first.mu.Lock()
			}
			a.Step("held")
			second.mu.Lock()
		})
	} else {
		s.Go("idle", func(*schedtest.Actor) {})
	}
	w.byName = map[string]*laneSlot{"a": &w.slots[0], "b": &w.slots[1]}
	w.queue = &laneQueue{w.slots, &w.slots[0]}
	for i := range w.slots {
		w.recs = append(w.recs, &laneRecord{&w.slots[i]})
		w.stats = append(w.stats, new(laneStats))
	}
	if p.uses(8) || p.uses(16) {
		w.tally = func() int {
			n := 0
			for i := range w.slots {
				x := w.stats[i].v
				if w.stats[i] == w.best {
					x += 2
				}
				n += x * w.slots[i].v
			}
			return n
		}
	}
	if p.uses(12) || p.uses(13) || p.uses(14) {
		w.first = func() int {
			switch {
			case w.list != nil:
				return w.list[0].v
			case w.each != nil:
				return w.each().v
			}
			return w.rec.slot.v
		}
	}
	for id := range worker(2) {
		var set laneOwn
		if p.uses(7) || p.uses(14) {
			set.rec = w.recs[id]
		}
		if p.uses(8) || p.uses(16) {
			set.stats = w.stats[id]
		}
		if set == (laneOwn{}) {
			s.Go("worker", func(a *schedtest.Actor) { p.run(a, w, id, laneOwn{}) })
		} else {
			s.Go("worker", func(a *schedtest.Actor) { p.run(a, w, id, set) })
		}
	}
	if p.Reader >= readSlot {
		s.Go("reader", func(a *schedtest.Actor) { p.readOne(a, w) })
	} else {
		s.Go("reader", func(a *schedtest.Actor) { p.read(a, w) })
	}
	schedtest.Lanes(s, 1, w.slots)
}

// check compares the symmetric searches with the full one, which has no lane
// key and no cached steps. It returns how many states symmetry saved.
func (p laneProgram) check(t *testing.T) int {
	m, err := schedtest.CompileCase(p, func(s *schedtest.Scenario, p laneProgram) { p.setup(s) })
	if err != nil {
		t.Fatal(err)
	}
	want, full := m.Explore(schedtest.Options{})
	if e := checkSearch(m, want, full, full); e != nil {
		t.Fatalf("%+v full search: %v", p, e)
	}
	// Wrapping a callback forces the general search with persistent IDs.
	snapshots, check := m, m.Check
	snapshots.Check = func(s schedtest.ModelState) error { return check(s) }
	saved := 0
	for name, m := range map[string]schedtest.Machine[schedtest.ModelState]{"walk": m, "snapshots": snapshots} {
		got, err := m.Explore(schedtest.Options{Symmetry: true})
		if e := checkSearch(m, got, err, full); e != nil {
			t.Errorf("%+v %s: %v", p, name, e)
		} else if err == nil {
			saved = want.States - got.States
		}
	}
	return saved
}

// TestLaneFull runs each operation next to one that changes the worker's slot
// and one that reads it. FuzzLaneFull covers the other pairs. The operations
// run in parallel, since the race detector makes the searches take minutes.
func TestLaneFull(t *testing.T) {
	var saved atomic.Int64
	var completed atomic.Int32
	t.Cleanup(func() {
		if completed.Load() == laneOps && saved.Load() == 0 {
			t.Error("symmetry merged no states")
		}
	})
	for op := range uint8(laneOps) {
		t.Run(fmt.Sprint("op", op), func(t *testing.T) {
			t.Parallel()
			for want := range uint8(laneWants) {
				for _, ops := range [][2]uint8{{op, 0}, {0, op}, {op, 1}} {
					saved.Add(int64(laneProgram{Ops: ops, Want: want, Joined: true}.check(t)))
					saved.Add(int64(laneProgram{Ops: ops, Want: want}.check(t)))
				}
				for reader := range uint8(laneReaders) {
					laneProgram{Ops: [2]uint8{0, op}, Want: want, Joined: true, Reader: reader}.check(t)
				}
			}
			laneProgram{Ops: [2]uint8{op, op}, Lock: true}.check(t)
			completed.Add(1)
		})
	}
}

// FuzzLaneFull compares symmetry with the full search on any pair of
// operations.
func FuzzLaneFull(f *testing.F) {
	f.Add(uint8(11), uint8(0), uint8(2), uint8(0), true, false)
	f.Add(uint8(5), uint8(4), uint8(0), uint8(0), false, true)
	f.Add(uint8(0), uint8(8), uint8(1), uint8(2), true, false)
	f.Fuzz(func(t *testing.T, first, second, want, reader uint8, joined, lock bool) {
		laneProgram{
			Ops: [2]uint8{first % laneOps, second % laneOps}, Want: want % laneWants,
			Reader: reader % laneReaders, Joined: joined, Lock: lock,
		}.check(t)
	})
}
