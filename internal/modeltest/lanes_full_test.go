package modeltest

import (
	"strings"
	"sync"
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
	// Lock adds an actor that breaks the declared lock order on one of two
	// branches that lead to the same step.
	Lock bool
}

const (
	laneOps    = 12
	laneShared = 8 // this and later operations share a reference to a slot
	laneWants  = 9
)

type laneSlot struct {
	v    int
	self *laneSlot
	mu   sync.Mutex
}

// laneRecord is a setup object that belongs to one worker.
type laneRecord struct{ slot *laneSlot }

type laneWorld struct {
	mu          sync.Mutex
	slots       []laneSlot
	total, done int

	owner *laneSlot
	list  []laneSlot
	each  func() *laneSlot
	rec   *laneRecord
}

// pause releases the lock for one step.
func (w *laneWorld) pause(a *schedtest.Actor) {
	w.mu.Unlock()
	a.Step("pause")
	w.mu.Lock()
}

// work runs one operation of worker id. rec is nil unless an operation
// needs it, because its address alone keeps the workers apart.
func (w *laneWorld) work(a *schedtest.Actor, op uint8, id worker, rec *laneRecord) {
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
		own := w.slots[id : id+1]
		w.mu.Unlock()
		w.slots[id].mu.Lock()
		own[0].v += 2
		w.slots[id].mu.Unlock()
		w.mu.Lock()
	case 7:
		rec.slot.v += w.total
	case 8:
		if w.owner == nil {
			w.owner = &w.slots[id]
		}
	case 9:
		if w.list == nil {
			w.list = w.slots[id : id+1]
		}
	case 10:
		if w.each == nil {
			own := &w.slots[id]
			w.each = func() *laneSlot { return own }
		}
	case 11:
		if w.rec == nil {
			w.rec = rec
		}
	}
}

// read folds the final state into one of laneWants values.
func (w *laneWorld) read() int {
	leader := w.owner
	if w.list != nil {
		leader = &w.list[0]
	}
	if w.each != nil {
		leader = w.each()
	}
	if w.rec != nil {
		leader = w.rec.slot
	}
	n := w.slots[0].v + w.slots[1].v + w.total
	if leader != nil {
		n = 3*n + leader.v%3
	}
	return n % laneWants
}

// run performs all operations of worker id.
func (p laneProgram) run(a *schedtest.Actor, w *laneWorld, id worker, rec *laneRecord) {
	w.mu.Lock()
	w.work(a, p.Ops[0], id, rec)
	if !p.Joined {
		w.mu.Unlock()
		w.mu.Lock()
	}
	w.work(a, p.Ops[1], id, rec)
	w.done++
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
	for id := range worker(2) {
		if p.uses(7) || p.uses(11) {
			rec := &laneRecord{&w.slots[id]}
			s.Go("worker", func(a *schedtest.Actor) { p.run(a, w, id, rec) })
		} else {
			s.Go("worker", func(a *schedtest.Actor) { p.run(a, w, id, nil) })
		}
	}
	s.Go("reader", func(*schedtest.Actor) {
		w.mu.Lock()
		if w.done == 2 && w.read() == int(p.Want) {
			panic("reached")
		}
		w.mu.Unlock()
	})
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
	// Wrapping a callback forces the general search with persistent IDs.
	snapshots, check := m, m.Check
	snapshots.Check = func(s schedtest.ModelState) error { return check(s) }
	shares := p.Ops[0] >= laneShared || p.Ops[1] >= laneShared
	saved := 0
	for name, m := range map[string]schedtest.Machine[schedtest.ModelState]{"walk": m, "snapshots": snapshots} {
		got, err := m.Explore(schedtest.Options{Symmetry: true})
		switch {
		case err != nil && strings.Contains(err.Error(), "symmetry unavailable"):
			if !shares {
				t.Errorf("%+v %s: %v", p, name, err)
			}
		case (err == nil) != (full == nil):
			t.Errorf("%+v %s: %v\nfull search: %v", p, name, err, full)
		case err == nil:
			saved = want.States - got.States
		}
	}
	return saved
}

// TestLaneFull runs each operation next to one that changes the worker's slot
// and one that reads it. FuzzLaneFull covers the other pairs.
func TestLaneFull(t *testing.T) {
	saved := 0
	for op := range uint8(laneOps) {
		for want := range uint8(laneWants) {
			for _, ops := range [][2]uint8{{op, 0}, {0, op}, {op, 1}} {
				saved += laneProgram{Ops: ops, Want: want, Joined: true}.check(t)
				saved += laneProgram{Ops: ops, Want: want}.check(t)
			}
		}
		laneProgram{Ops: [2]uint8{op, op}, Lock: true}.check(t)
	}
	if saved == 0 {
		t.Error("symmetry merged no states")
	}
}

// FuzzLaneFull compares symmetry with the full search on any pair of
// operations.
func FuzzLaneFull(f *testing.F) {
	f.Add(uint8(8), uint8(0), uint8(2), true, false)
	f.Add(uint8(5), uint8(4), uint8(0), false, true)
	f.Fuzz(func(t *testing.T, first, second, want uint8, joined, lock bool) {
		laneProgram{Ops: [2]uint8{first % laneOps, second % laneOps}, Want: want % laneWants, Joined: joined, Lock: lock}.check(t)
	})
}
