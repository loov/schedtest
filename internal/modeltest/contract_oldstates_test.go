package modeltest

import (
	"bytes"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// reading has methods that use old.
type reading struct {
	mu, other sync.Mutex
	rw        sync.RWMutex
	n, m      int
}

func (c *reading) add(k int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.n += k
	//schedtest:assert c.n == old(c.n)+k
}

// tail works on after the assert, with the lock still held.
func (c *reading) tail(k int) {
	c.mu.Lock()
	//schedtest:assert old(c.n) < 9
	c.n = 0
	c.other.Lock()
	c.m ^= 1
	c.other.Unlock()
	c.n = k
	c.mu.Unlock()
}

// sections takes the lock several times before the section with the assert.
func (c *reading) sections(k int) {
	for range 4 {
		c.mu.Lock()
		c.n = (c.n + 1) % 5
		c.other.Lock()
		c.other.Unlock()
		c.mu.Unlock()
	}
	c.mu.Lock()
	c.n += k
	//schedtest:assert c.n == old(c.n)+k
	c.mu.Unlock()
}

func (c *reading) read(k int) {
	c.rw.RLock()
	c.other.Lock()
	c.other.Unlock()
	//schedtest:assert c.m == old(c.m)
	c.rw.RUnlock()
	c.rw.Lock()
	c.m += k
	//schedtest:assert c.m == old(c.m)+k
	c.rw.Unlock()
}

// readingPart leads to a reading.
type readingPart struct{ of *reading }

func (p *readingPart) add(k int) {
	p.of.mu.Lock()
	defer func() {
		p.of.mu.Unlock()
	}()
	p.of.n += k
	//schedtest:assert p.of.n == old(p.of.n)+k
}

func (c *reading) unlock() { c.mu.Unlock() }

func (c *reading) helper(k int) {
	c.mu.Lock()
	defer c.unlock()
	c.n += k
	//schedtest:assert c.n == old(c.n)+k
}

// call holds the lock while it calls a function value, which cannot wait.
func (c *reading) call(f func()) {
	c.mu.Lock()
	f()
	//schedtest:assert c.n == old(c.n)+1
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
			case "sections":
				a.sections(1)
			case "read":
				a.read(1)
			case "helper":
				a.helper(1)
			case "call":
				a.wait()
				a.call(func() { a.n++ })
			case "part":
				(&readingPart{of: a}).add(1)
			}
		}
	})
}

var readingCases = []readingCase{{"add", 5, 4}, {"tail", 5, 3}, {"sections", 4, 2}, {"read", 4, 3}, {"part", 5, 4}, {"helper", 5, 4}, {"call", 4, 3}}

// TestOldStates checks that old adds no states where a lock is held at every
// assert. The value that a lock guards is part of the state anyway.
func TestOldStates(t *testing.T) {
	src, err := os.ReadFile("contract_oldstates_test.go")
	if err != nil {
		t.Fatal(err)
	}
	without := bytes.ReplaceAll(src, []byte("//schedtest"+":assert"), []byte("//"))
	for _, c := range readingCases {
		c.actors, c.times = 2, 2
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var states []int
			for _, text := range [][]byte{without, src} {
				cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"contract_oldstates_test.go": text}}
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
				t.Errorf("%d states with old, %d without", states[1], states[0])
			}
		})
	}
}

// laneTable has a slot for each worker.
type laneTable struct {
	mu    sync.Mutex
	slots []int
}

// own keeps the value of the slot of the worker itself.
func (w *laneTable) own(a *schedtest.Actor, id worker) {
	w.mu.Lock()
	a.Step("work")
	w.slots[id]++
	//schedtest:assert w.slots[id] == old(w.slots[id])+1
	w.mu.Unlock()
}

// first keeps the value of slot 0 for each worker. The local variable leaves
// old no value from the start.
func (w *laneTable) first(a *schedtest.Actor, id worker) {
	slots := w.slots
	w.mu.Lock()
	a.Step("work")
	slots[id]++
	//schedtest:assert old(slots[0]) < 9
	w.mu.Unlock()
}

// TestOldLanes merges workers that keep a value of their own slot, and no
// workers that keep one of a fixed slot.
func TestOldLanes(t *testing.T) {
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

func BenchmarkOld(b *testing.B) {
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
