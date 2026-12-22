package modeltest

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/modeltest/testdata/snapshotprogram"
)

// reading has methods that take snapshots.
type reading struct {
	mu, other sync.Mutex
	rw        sync.RWMutex
	n, m      int
}

func (c *reading) add(k int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	//schedtest:snapshot before = c.n
	c.n += k
	//schedtest:assert c.n == before+k
}

// tail works on after the assert, with the lock still held.
func (c *reading) tail(k int) {
	c.mu.Lock()
	//schedtest:snapshot before = c.n
	//schedtest:assert before < 9
	c.n = 0
	c.other.Lock()
	c.m ^= 1
	c.other.Unlock()
	c.n = k
	c.mu.Unlock()
}

func (c *reading) read(k int) {
	c.rw.RLock()
	//schedtest:snapshot before = c.m
	c.other.Lock()
	c.other.Unlock()
	//schedtest:assert c.m == before
	c.rw.RUnlock()
	c.rw.Lock()
	//schedtest:snapshot write = c.m
	c.m += k
	//schedtest:assert c.m == write+k
	c.rw.Unlock()
}

// call holds the lock while it calls a function value, which cannot wait.
func (c *reading) call(f func()) {
	c.mu.Lock()
	//schedtest:snapshot before = c.n
	f()
	//schedtest:assert c.n == before+1
	c.mu.Unlock()
}

func (c *reading) wait() {
	c.mu.Lock()
	for c.n < 0 {
		sync.NewCond(&c.mu).Wait()
	}
	c.mu.Unlock()
}

// readingCase runs a method of reading in several actors.
type readingCase struct {
	name          string
	actors, times int
}

func (c readingCase) setup(s *schedtest.Scenario) {
	a := &reading{}
	s.Group("a", c.actors, func(actor *schedtest.Actor) {
		for range c.times {
			switch c.name {
			case "add":
				a.add(1)
			case "tail":
				a.tail(actor.Index())
			case "read":
				a.read(1)
			case "call":
				a.wait()
				a.call(func() { a.n++ })
			}
		}
	})
}

var readingCases = []readingCase{{"add", 5, 4}, {"tail", 5, 3}, {"read", 4, 3}, {"call", 4, 3}}

// TestSnapshotStates checks that a snapshot adds no states while a lock guards
// the value, which is part of the state anyway.
func TestSnapshotStates(t *testing.T) {
	src, err := os.ReadFile("contract_snapshotstates_test.go")
	if err != nil {
		t.Fatal(err)
	}
	without := bytes.ReplaceAll(src, []byte("//schedtest"+":"), []byte("//"))
	for _, c := range readingCases {
		c.actors, c.times = 2, 2
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var states []int
			for _, text := range [][]byte{without, src} {
				cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"contract_snapshotstates_test.go": text}}
				m, err := schedtest.CompileCaseWithConfig(cfg, c, func(s *schedtest.Scenario, c readingCase) { c.setup(s) })
				if err != nil {
					t.Fatal(err)
				}
				r, err := m.Explore(schedtest.Options{})
				if err != nil {
					t.Fatal(err)
				}
				states = append(states, r.States)
			}
			if states[0] != states[1] {
				t.Errorf("%d states with snapshots, %d without", states[1], states[0])
			}
		})
	}
}

// TestSnapshotActs lets another actor change a value between a directive that
// keeps it and an operation in the same step. Each schedule without a switch
// there passes.
func TestSnapshotActs(t *testing.T) {
	const program = `package snapshotprogram

import ("context"; "sync"; "sync/atomic")
import "github.com/loov/schedtest"

type world struct {
	mu     sync.Mutex
	rw     sync.RWMutex
	once   sync.Once
	cond   *sync.Cond
	group  sync.WaitGroup
	at     atomic.Int32
	hits   chan int
	done   chan int
	ctx    context.Context
	cancel func()
	n      int
}

//LINE
func Setup(s *schedtest.Scenario) {
	w := &world{hits: make(chan int, 1), done: make(chan int)}
	w.cond = sync.NewCond(&w.mu)
	w.ctx, w.cancel = context.WithCancel(context.Background())
	s.Go("a", func(*schedtest.Actor) { FIRST(w) })
	s.Go("b", func(*schedtest.Actor) { CHANGE })
}

func snapshot(w *world) {
	//schedtest:snapshot before = READ
	ACT
	//schedtest:assert READ == before
}

//schedtest:ensures READ == old(READ)
func ensures(w *world) { ACT }
`
	src, err := os.ReadFile("testdata/snapshotprogram/program.go")
	if err != nil {
		t.Fatal(err)
	}
	setup := bytes.Count(src[:bytes.Index(src, []byte("func Setup"))], []byte("\n")) + 1
	for _, tt := range []struct {
		read, change, act string
		shared            bool
	}{
		{"len(w.hits)", "w.hits <- 1", "close(w.done)", false},
		{"len(w.hits)", "w.hits <- 1", "w.cancel()", false},
		{"len(w.hits)", "w.hits <- 1", "w.cond.Broadcast()", false},
		{"len(w.hits)", "w.hits <- 1", "w.group.Add(1)", false},
		{"w.at.Load()", "w.at.Add(1)", "close(w.done)", false},
		{"w.ctx.Err() == nil", "w.cancel()", "close(w.done)", false},
		{"w.mu.Locked()", "w.mu.Lock()", "close(w.done)", false},
		{"w.rw.Locked()", "w.rw.Lock()", "close(w.done)", false},
		{"w.rw.Readers()", "w.rw.RLock()", "close(w.done)", false},
		{"w.group.Count()", "w.group.Add(1)", "close(w.done)", false},
		{"w.once.Done()", "w.once.Do(func() {})", "close(w.done)", false},
		{"w.n", "w.n++", "close(w.done)", true},
	} {
		for _, first := range []string{"snapshot", "ensures"} {
			t.Run(first+" "+tt.read+" "+tt.act, func(t *testing.T) {
				t.Parallel()
				text := strings.NewReplacer("READ", tt.read, "CHANGE", tt.change, "ACT", tt.act, "FIRST", first, "//LINE", fmt.Sprintf("//line program.go:%d", setup)).Replace(program)
				m, err := schedtest.ModelConfig{SharedMemory: tt.shared, Overlay: map[string][]byte{"program.go": []byte(text)}}.Compile(snapshotprogram.Setup)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), " failed at program.go") {
					t.Error("want a failed check, got", err)
				}
			})
		}
	}
}

// laneTable has a slot for each worker.
type laneTable struct {
	mu    sync.Mutex
	slots []int
}

// own keeps the value of the slot of the worker itself.
func (w *laneTable) own(a *schedtest.Actor, id worker) {
	//schedtest:snapshot me = id
	w.mu.Lock()
	//schedtest:snapshot before = w.slots[id]
	a.Step("work")
	w.slots[id]++
	//schedtest:assert w.slots[id] == before+1 && me == id
	w.mu.Unlock()
}

// first keeps the value of slot 0 for each worker.
func (w *laneTable) first(a *schedtest.Actor, id worker) {
	w.mu.Lock()
	//schedtest:snapshot before = w.slots[0]
	a.Step("work")
	w.slots[id]++
	//schedtest:assert before < 9
	w.mu.Unlock()
}

// TestSnapshotLanes merges workers that keep a value of their own slot, and no
// workers that keep one of a fixed slot.
func TestSnapshotLanes(t *testing.T) {
	for _, first := range []bool{false, true} {
		m, err := schedtest.CompileCase(first, func(s *schedtest.Scenario, first bool) {
			w := &laneTable{slots: make([]int, 3)}
			for id := range worker(3) {
				if first {
					s.Go("worker", func(a *schedtest.Actor) { w.first(a, id) })
				} else {
					s.Go("worker", func(a *schedtest.Actor) { w.own(a, id) })
				}
			}
			schedtest.Lanes(s, 0, w.slots)
		})
		if err != nil {
			t.Fatal(err)
		}
		full := m.Search(t, schedtest.Options{})
		got := m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
		if refused := strings.Contains(m.Explain(schedtest.Options{Symmetry: true}), "no states merge"); refused != first || got.States < full.States == first {
			t.Errorf("first %t: %d of %d states, refused %t", first, got.States, full.States, refused)
		}
	}
}

func BenchmarkSnapshot(b *testing.B) {
	for _, c := range readingCases {
		b.Run(c.name, func(b *testing.B) {
			for b.Loop() {
				m, err := schedtest.CompileCase(c, func(s *schedtest.Scenario, c readingCase) { c.setup(s) })
				if err != nil {
					b.Fatal(err)
				}
				if _, err := m.Explore(schedtest.Options{}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
