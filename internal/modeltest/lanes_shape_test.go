package modeltest

import (
	"context"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// laneShape encodes a scenario whose workers reach setup data through their
// slots, closures and shared tables. Every worker runs Ops, one critical
// section each. The reader fails if it computes Want, so comparing results over
// Want compares the outcomes that two searches reach.
type laneShape struct {
	Workers int
	Ops     [3]uint8
	Reader  uint8
	Want    uint8
	// Links makes each slot point at its neighbour.
	Links bool
}

const (
	shapeOps     = 20
	shapeScans   = 4 // this and later readers visit the slots in order, as 3 does
	shapeReaders = 11
	shapeWants   = 11
)

type shapeSlot struct {
	v    int
	data *laneStats
	next *shapeSlot
	keep *int
}

// shapePeer identifies its worker by a field.
type shapePeer struct {
	id, v int
	slot  *shapeSlot
}

type shapeWorld struct {
	mu          sync.Mutex
	slots       []shapeSlot
	stats       []*laneStats
	peers       []*shapePeer
	lead        *shapePeer
	cur         *shapeSlot
	best        *laneStats
	total, done int
	started     int
	// The parts of fold that use the data of a kind of operation. They are nil
	// without one, since nothing else shows which worker the data belongs to.
	foldStats, foldPeers, foldLead func() int
}

// shapeOwn is what a worker captures. The parts are nil unless an operation
// needs them, because their address alone keeps the workers apart.
type shapeOwn struct {
	peer   *shapePeer
	stats  *laneStats
	pair   *laneStats
	weight *int // equals the worker's index
}

// shapePair holds the first two slots.
type shapePair struct{ x, y *shapeSlot }

func (w *shapeWorld) peer(i int) *shapePeer { return w.peers[i] }

func (w *shapeWorld) work(a *schedtest.Actor, op uint8, id worker, own shapeOwn) {
	slot := &w.slots[id]
	switch op {
	case 0:
		// Tie the value to the other data, so that the search meets the
		// slots in a different order for different data.
		slot.v = a.Choose("value", 2)
		if slot.data != nil {
			slot.v += slot.data.v
		}
		if w.lead != nil {
			slot.v += w.lead.id
		}
		slot.v = 1 + slot.v%2
	case 1:
		if slot.data != nil {
			slot.data.v = 1 + a.Choose("data", 2)
		}
	case 2:
		slot.data = nil
	case 3:
		if w.lead == nil {
			w.lead = own.peer
		}
	case 4:
		w.total += w.fold() % 2
	case 5:
		if slot.next != nil {
			slot.v += slot.next.v
		}
	case 6:
		slot.next = nil
	case 7:
		own.stats.v = 1 + a.Choose("stats", 2)
	case 8:
		w.total += slot.v
	case 9:
		w.peer(int(id)).v = 1 + a.Choose("peer", 2)
	case 10:
		slot.keep = &slot.v
		w.mu.Unlock()
		a.Step("keep")
		w.mu.Lock()
		*slot.keep = 2
	case 11:
		if w.cur == nil {
			w.cur = slot
		}
	case 12:
		own.pair.v += slot.v
	case 13:
		if w.best == nil {
			w.best = own.stats
		}
	case 14:
		if *own.weight == 1 {
			slot.v = 2
		}
	}
}

func (p laneShape) uses(ops ...uint8) bool {
	for _, op := range ops {
		if p.Ops[0] == op || p.Ops[1] == op || p.Ops[2] == op {
			return true
		}
	}
	return false
}

func (p laneShape) run(a *schedtest.Actor, w *shapeWorld, id worker, own shapeOwn) {
	for _, op := range p.Ops {
		w.mu.Lock()
		w.work(a, op, id, own)
		w.mu.Unlock()
	}
	w.mu.Lock()
	w.done++
	w.mu.Unlock()
}

// runLast also counts whether the last worker starts first.
func (p laneShape) runLast(a *schedtest.Actor, w *shapeWorld, id worker, own shapeOwn, last func() bool) {
	w.mu.Lock()
	w.started++
	first := w.started == 1
	w.mu.Unlock()
	p.run(a, w, id, own)
	w.mu.Lock()
	if first && last() {
		w.total++
	}
	w.mu.Unlock()
}

// fold treats the workers alike.
func (w *shapeWorld) fold() int {
	n := w.total
	for i := range w.slots {
		s := &w.slots[i]
		x := 1 + s.v
		if w.cur == s {
			x *= 3
		}
		if s.next != nil {
			x += 5 * s.v * s.next.v
		}
		n += x
	}
	if w.foldStats != nil {
		n += w.foldStats()
	}
	if w.foldPeers != nil {
		n += w.foldPeers()
	}
	if w.foldLead != nil {
		n += w.foldLead()
	}
	return n
}

// pairs sets the functions that pair each slot with the other data of the same
// worker.
func (p laneShape) pairs(w *shapeWorld) {
	if p.uses(1, 2, 7, 13) {
		w.foldStats = func() int {
			n := 0
			for i, st := range w.stats {
				x := 2 * st.v
				if w.best == st {
					x += 3
				}
				n += x * (1 + w.slots[i].v)
			}
			return n
		}
	}
	if w.peers != nil {
		w.foldPeers = func() int {
			n := 0
			for i, peer := range w.peers {
				n += 4 * peer.v * (1 + w.slots[i].v)
			}
			return n
		}
	}
	if p.uses(3) {
		w.foldLead = func() int {
			n := 0
			for i := range w.slots {
				if w.lead != nil && w.lead.id == i {
					n += 3 * (1 + w.slots[i].v)
				}
			}
			return n
		}
	}
}

// pause releases the lock for one step.
func (w *shapeWorld) pause(a *schedtest.Actor) {
	w.mu.Unlock()
	a.Step("pause")
	w.mu.Lock()
}

// read looks at the slots in one step, or chooses one and keeps its index.
func (p laneShape) read(a *schedtest.Actor, w *shapeWorld, x, y *shapeSlot) {
	w.mu.Lock()
	n := 0
	switch p.Reader {
	case 1:
		n = x.v + y.v
	case 2:
		i := a.Choose("worker", len(w.slots))
		first := w.slots[i].v
		w.pause(a)
		n = 3*first + w.slots[i].v
	}
	p.finish(w, n)
}

// scan visits the slots in order over several steps, or keeps the first of
// several that are alike. Symmetry merges no states
// of a program that contains such code, so the other readers must not.
func (p laneShape) scan(a *schedtest.Actor, w *shapeWorld) {
	w.mu.Lock()
	n := 0
	switch p.Reader {
	case 3:
		var last *shapeSlot
		for i := range w.slots {
			if last == nil || w.slots[i].v > last.v {
				last = &w.slots[i]
			}
		}
		w.pause(a)
		n = last.v
	case shapeScans:
		for i := range w.slots {
			n = 3*n + w.slots[i].v
			w.pause(a)
		}
	case shapeScans + 1:
		first := w.slots[0].v
		w.pause(a)
		n = 3*first + w.slots[0].v
	case shapeScans + 2:
		st := w.stats[0]
		w.pause(a)
		for i := range w.stats {
			if w.stats[i] == st {
				n = 3*w.slots[i].v + st.v
			}
		}
	case shapeScans + 3:
		peer := w.peers[1]
		w.pause(a)
		n = 3*peer.slot.v + peer.v
	}
	p.finish(w, n)
}

func (p laneShape) finish(w *shapeWorld, n int) {
	if w.done == p.Workers && (n+w.fold())%shapeWants == int(p.Want) {
		panic("reached")
	}
	w.mu.Unlock()
}

func (p laneShape) setup(s *schedtest.Scenario) {
	w := &shapeWorld{slots: make([]shapeSlot, p.Workers)}
	pairs := []*laneStats{{}, {}}
	for i := range w.slots {
		w.stats = append(w.stats, new(laneStats))
		if p.uses(1, 2) {
			w.slots[i].data = w.stats[i]
		}
		if p.Links {
			w.slots[i].next = &w.slots[(i+1)%p.Workers]
		}
	}
	if p.uses(9) || p.Reader == shapeScans+3 {
		for i := range w.slots {
			peer := &shapePeer{slot: &w.slots[i]}
			if p.uses(3) {
				peer.id = i // tells the workers apart
			}
			w.peers = append(w.peers, peer)
		}
	}
	p.pairs(w)
	slots := w.slots
	for id := range worker(p.Workers) {
		var own shapeOwn
		switch {
		case !p.uses(3):
		case w.peers != nil:
			own.peer = w.peers[id]
		default:
			own.peer = &shapePeer{id: int(id)}
		}
		if p.uses(7, 13) {
			own.stats = w.stats[id]
		}
		if p.uses(12) {
			own.pair = pairs[id/2]
		}
		if p.uses(14) {
			weight := int(id)
			own.weight = &weight
		}
		switch {
		// Operations 15 to 19 use the index in different ways to tell which
		// worker is last, after the other operations. A closure of its own
		// for each keeps one from hiding another.
		case p.uses(15):
			s.Go("worker", func(a *schedtest.Actor) { p.runLast(a, w, id, own, func() bool { return id == 1 }) })
		case p.uses(16):
			s.Go("worker", func(a *schedtest.Actor) {
				p.runLast(a, w, id, own, func() bool { return id == worker(len(w.slots)-1) })
			})
		case p.uses(17):
			s.Go("worker", func(a *schedtest.Actor) { p.runLast(a, w, id, own, func() bool { return &slots[id/2] != &slots[id] }) })
		case p.uses(18):
			s.Go("worker", func(a *schedtest.Actor) { p.runLast(a, w, id, own, func() bool { return len(slots[id:]) == 1 }) })
		case p.uses(19):
			last := func() bool { return id == 1 }
			s.Go("worker", func(a *schedtest.Actor) { p.runLast(a, w, id, own, last) })
		case own == (shapeOwn{}):
			s.Go("worker", func(a *schedtest.Actor) { p.run(a, w, id, shapeOwn{}) })
		default:
			s.Go("worker", func(a *schedtest.Actor) { p.run(a, w, id, own) })
		}
	}
	switch x, y := &w.slots[0], &w.slots[1]; {
	// The last two scans read a slot through a pointer that setup stored and
	// keep the value over a step. The code of scan alone would show that they
	// visit the slots in order.
	case p.Reader == shapeScans+4:
		s.Go("reader", func(a *schedtest.Actor) {
			w.mu.Lock()
			first, seen := x.v, w.done
			w.pause(a)
			p.finish(w, 3*seen+first+5*y.v)
		})
	case p.Reader == shapeScans+5:
		pair := &shapePair{x, y}
		s.Go("reader", func(a *schedtest.Actor) {
			w.mu.Lock()
			first, seen := pair.x.v, w.done
			w.pause(a)
			p.finish(w, 3*seen+first+5*pair.y.v)
		})
	case p.Reader == shapeScans+6:
		front := func() int { return slots[0].v }
		s.Go("reader", func(a *schedtest.Actor) {
			w.mu.Lock()
			first, seen := front(), w.done
			w.pause(a)
			p.finish(w, 3*seen+first+5*w.slots[1].v)
		})
	case p.Reader == 3 || p.Reader >= shapeScans:
		s.Go("reader", func(a *schedtest.Actor) { p.scan(a, w) })
	case p.Reader == 1:
		s.Go("reader", func(a *schedtest.Actor) { p.read(a, w, x, y) })
	default:
		s.Go("reader", func(a *schedtest.Actor) { p.read(a, w, nil, nil) })
	}
	schedtest.Lanes(s, 0, slots)
	if w.peers != nil {
		schedtest.Lanes(s, 0, w.peers)
	}
}

// laneSync is laneShape for contexts, timers and channels, which turn off the
// transition cache.
type laneSync struct {
	Workers int
	Ops     [2]uint8
	Reader  uint8
	Want    uint8
}

const (
	syncOps     = 10
	syncReaders = 5
)

type syncWorld struct {
	mu     sync.Mutex
	slots  []int
	timers []*time.Timer
	queue  chan syncRequest
	done   int
	fired  int
}

type syncRequest struct {
	ctx   context.Context
	reply chan int
}

// syncOwn is the setup data of one worker, nil unless an operation needs it.
type syncOwn struct {
	ctx    context.Context
	cancel context.CancelFunc
	reply  chan int
	timer  *time.Timer
}

func (w *syncWorld) work(a *schedtest.Actor, op uint8, id worker, own syncOwn) {
	switch op {
	case 0:
		n := 1 + a.Choose("value", 2)
		w.mu.Lock()
		w.slots[id] = n
		w.mu.Unlock()
	case 1:
		select {
		case w.queue <- syncRequest{ctx: own.ctx}:
		default:
		}
	case 2:
		if a.Choose("cancel", 2) == 0 {
			own.cancel()
		}
	case 3:
		child, stop := context.WithCancel(own.ctx)
		a.Step("child")
		if child.Err() != nil {
			w.mu.Lock()
			w.slots[id] += 2
			w.mu.Unlock()
		}
		stop()
	case 4:
		if a.Choose("stop", 2) == 0 {
			own.timer.Stop()
		}
	case 5:
		w.queue <- syncRequest{reply: own.reply}
	case 6:
		select {
		case n := <-own.reply:
			w.mu.Lock()
			w.slots[id] += n
			w.mu.Unlock()
		default:
		}
	case 7:
		select {
		case <-own.timer.C:
			w.mu.Lock()
			w.slots[id]++
			w.mu.Unlock()
		default:
		}
	case 8:
		if a.Choose("reset", 2) == 0 {
			own.timer.Reset(2 * time.Second)
		}
	case 9:
		time.AfterFunc(time.Second, func() {
			w.mu.Lock()
			w.slots[id]++
			w.fired++
			w.mu.Unlock()
		})
	}
}

func (p laneSync) uses(ops ...uint8) bool {
	for _, op := range ops {
		if p.Ops[0] == op || p.Ops[1] == op {
			return true
		}
	}
	return false
}

func (p laneSync) setup(s *schedtest.Scenario) {
	w := &syncWorld{slots: make([]int, p.Workers), queue: make(chan syncRequest, 2*p.Workers)}
	contexts := make([]context.Context, p.Workers)
	for id := range worker(p.Workers) {
		var own syncOwn
		if p.uses(1, 2, 3) {
			own.ctx, own.cancel = context.WithCancel(context.Background())
			contexts[id] = own.ctx
		}
		if p.uses(5, 6) {
			own.reply = make(chan int, 2)
		}
		if p.uses(4, 7, 8) {
			own.timer = time.NewTimer(time.Second)
			w.timers = append(w.timers, own.timer)
		}
		s.Go("worker", func(a *schedtest.Actor) {
			for _, op := range p.Ops {
				w.work(a, op, id, own)
			}
			w.mu.Lock()
			w.done++
			w.mu.Unlock()
		})
	}
	switch p.Reader {
	case 0:
		// Another actor can run between two calls of Err, so this reader
		// visits the workers over several steps.
		s.Go("reader", func(a *schedtest.Actor) {
			n := 0
			for i, ctx := range contexts {
				if ctx != nil && ctx.Err() != nil {
					n = 3*n + i
				}
			}
			p.finish(w, n)
		})
	case 1:
		s.Go("reader", func(a *schedtest.Actor) {
			for _, t := range w.timers {
				t.Stop()
			}
			p.finish(w, 0)
		})
	default:
		s.Go("reader", func(a *schedtest.Actor) { p.read(a, w) })
	}
	schedtest.Lanes(s, 0, w.slots)
}

func (p laneSync) read(a *schedtest.Actor, w *syncWorld) {
	n := 0
	switch p.Reader {
	case 2:
		select {
		case r := <-w.queue:
			a.Step("got")
			if r.reply != nil {
				r.reply <- 1
			}
			if r.ctx != nil && r.ctx.Err() != nil {
				n++
			}
		default:
		}
	case 3:
		if len(w.timers) > 0 {
			w.timers[a.Choose("reset", len(w.timers))].Reset(2 * time.Second)
		}
	}
	p.finish(w, n)
}

func (p laneSync) finish(w *syncWorld, n int) {
	w.mu.Lock()
	if w.done == p.Workers {
		for i, v := range w.slots {
			x := 1 + v
			if len(w.timers) > 0 && fired(w.timers[i]) {
				x *= 4
			}
			n += x
		}
		if (n+w.fired)%shapeWants == int(p.Want) {
			panic("reached")
		}
	}
	w.mu.Unlock()
}

// sameFailures compares symmetry with the full search. It reports whether the
// search failed and how many states symmetry saved.
func sameFailures[P any](t *testing.T, p P, setup func(*schedtest.Scenario, P)) (bool, int) {
	t.Helper()
	m, err := schedtest.CompileCase(p, setup)
	if err != nil {
		t.Fatalf("%+v: %v", p, err)
	}
	want, full := m.Explore(schedtest.Options{MaxRuns: 100000})
	if full == nil && !want.Complete || full != nil && strings.Contains(full.Error(), "too many simultaneous timer callbacks") {
		return false, 0
	}
	if e := checkSearch(m, want, full, full); e != nil {
		t.Fatalf("%+v full search: %v", p, e)
	}
	if full != nil && !strings.Contains(full.Error(), "reached") {
		t.Fatalf("%+v: %v", p, full)
	}
	got, err := m.Explore(schedtest.Options{Symmetry: true})
	if err != nil && strings.Contains(err.Error(), "symmetry unavailable") {
		// A refusal never hides a failure.
		return full != nil, 0
	}
	if e := checkSearch(m, got, err, full); e != nil {
		t.Errorf("%+v: %v", p, e)
	}
	if got.SymmetryDropped != "" {
		t.Errorf("%+v: %s", p, got.SymmetryDropped)
	}
	// A graph forces the general search with persistent IDs, which reuses
	// neither keys nor steps.
	general, gerr := m.Explore(schedtest.Options{Symmetry: true, Graph: new(schedtest.StateGraph)})
	if e := checkSearch(m, general, gerr, full); e != nil {
		t.Errorf("%+v general search: %v", p, e)
	} else if err == nil && general != got {
		t.Errorf("%+v: %v, general search %v", p, got, general)
	}
	parallel, perr := m.Explore(schedtest.Options{Symmetry: true, Workers: 2})
	if e := checkSearch(m, parallel, perr, full); e != nil {
		t.Errorf("%+v with two workers: %v", p, e)
	}
	return full != nil, want.States - got.States
}

func shapeSetup(s *schedtest.Scenario, p laneShape) { p.setup(s) }
func syncSetup(s *schedtest.Scenario, p laneSync)   { p.setup(s) }

// shapeRuns is the number of programs of each kind that TestLaneShapes
// tries. The race detector slows the searches about thirtyfold and finds
// nothing in them, since they run on one goroutine.
var shapeRuns = 300

// TestLaneShapes compares symmetry with the full search on random programs.
func TestLaneShapes(t *testing.T) {
	runs := shapeRuns
	if testing.Short() {
		runs = min(runs, 60)
	}
	rng := rand.New(rand.NewPCG(1, 5))
	pick := func(n int) uint8 { return uint8(rng.IntN(n)) }
	failed, saved := 0, 0
	for range runs {
		fail, n := sameFailures(t, laneShape{
			Workers: 2 + rng.IntN(2), Ops: [3]uint8{pick(shapeOps), pick(shapeOps), pick(shapeOps)}, Reader: pick(shapeReaders),
			Want: pick(shapeWants), Links: rng.IntN(4) == 0,
		}, shapeSetup)
		if fail {
			failed++
		} else {
			saved += n
		}
		fail, n = sameFailures(t, laneSync{
			Workers: 2, Ops: [2]uint8{pick(syncOps), pick(syncOps)}, Reader: pick(syncReaders), Want: pick(shapeWants),
		}, syncSetup)
		if fail {
			failed++
		} else {
			saved += n
		}
	}
	if failed == 0 || failed == 2*runs || saved == 0 {
		t.Errorf("%d of %d programs fail, symmetry saved %d states", failed, 2*runs, saved)
	}
}

// FuzzLaneShape and FuzzLaneSync compare the searches on any program.
func FuzzLaneShape(f *testing.F) {
	f.Add(uint8(3), uint8(1), uint8(2), uint8(0), uint8(0), uint8(0), false)
	f.Add(uint8(2), uint8(3), uint8(4), uint8(0), uint8(1), uint8(0), true)
	// The reader keeps a value that it read through a pointer to one slot.
	f.Add(uint8(0), uint8(8), uint8(0), uint8(8), uint8(shapeScans+4), uint8(2), false)
	f.Add(uint8(0), uint8(8), uint8(0), uint8(8), uint8(shapeScans+5), uint8(5), false)
	// The weight of a worker equals its index.
	f.Add(uint8(0), uint8(0), uint8(14), uint8(8), uint8(2), uint8(4), false)
	f.Add(uint8(1), uint8(0), uint8(14), uint8(8), uint8(2), uint8(9), false)
	// The worker compares its index with a constant.
	f.Add(uint8(0), uint8(15), uint8(6), uint8(6), uint8(0), uint8(3), false)
	f.Add(uint8(1), uint8(15), uint8(6), uint8(6), uint8(0), uint8(4), false)
	// The other ways to tell which worker is last.
	f.Add(uint8(0), uint8(16), uint8(6), uint8(6), uint8(0), uint8(3), false)
	f.Add(uint8(0), uint8(17), uint8(6), uint8(6), uint8(0), uint8(3), false)
	f.Add(uint8(0), uint8(18), uint8(6), uint8(6), uint8(0), uint8(3), false)
	f.Add(uint8(0), uint8(19), uint8(6), uint8(6), uint8(0), uint8(3), false)
	// The reader keeps a value that a function returned.
	f.Add(uint8(0), uint8(0), uint8(8), uint8(0), uint8(shapeScans+6), uint8(2), false)
	f.Fuzz(func(t *testing.T, workers, a, b, c, reader, want uint8, links bool) {
		sameFailures(t, laneShape{
			Workers: 2 + int(workers%2), Ops: [3]uint8{a % shapeOps, b % shapeOps, c % shapeOps},
			Reader: reader % shapeReaders, Want: want % shapeWants, Links: links,
		}, shapeSetup)
	})
}

func FuzzLaneSync(f *testing.F) {
	f.Add(uint8(2), uint8(1), uint8(0), uint8(0), uint8(0))
	f.Fuzz(func(t *testing.T, workers, a, b, reader, want uint8) {
		sameFailures(t, laneSync{
			Workers: 2 + int(workers%2), Ops: [2]uint8{a % syncOps, b % syncOps},
			Reader: reader % syncReaders, Want: want % shapeWants,
		}, syncSetup)
	})
}
