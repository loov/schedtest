package modeltest

import (
	"context"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// number lets a map or channel hold a heap reference behind an interface.
type number interface {
	// Value returns the integer behind the interface.
	Value() int
}

// item stores the integer used to identify a relocated object.
type item struct{ n int }

// Value reads the payload through a possibly relocated pointer.
func (it *item) Value() int { return it.n }

// TestBackingRoots checks that collection traces boxed references inside map
// entries and queued messages.
func TestBackingRoots(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		m := make(map[int]number)
		q := make(chan *item, 2)
		s.Go("producer", func(a *schedtest.Actor) {
			// A discarded object forces the collector to change addresses.
			m[0] = &item{n: 99}
			m[1] = &item{n: 7}
			delete(m, 0)
			q <- &item{n: 11}
			a.Step("collect")
			if m[1].Value() != 7 || (<-q).Value() != 11 {
				panic("lost fixed root")
			}
			tmp := map[int]*item{4: {n: 21}, 3: {n: 20}}
			inner := make(chan number, 1)
			inner <- &item{n: 22}
			for k, v := range tmp {
				a.Step("iteration")
				if v != tmp[k] || v.n != k+17 {
					panic("lost alias")
				}
			}
			if (<-inner).Value() != 22 {
				panic("lost dynamic root")
			}
		})
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

// TestReclaimBackingStores checks that unreachable backing stores stop
// contributing new states.
func TestReclaimBackingStores(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("", func(a *schedtest.Actor) {
			for {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				<-ctx.Done()
				q := make(chan int, 1)
				q <- 3
				a.Step("loop")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	st := m.Search(t, schedtest.Options{MaxSteps: 20})
	if !st.Complete || st.States > 6 {
		t.Fatal(st)
	}
}

// TestMoveParkedMutex drops an earlier allocation while an actor waits. Its
// saved guard and frame must follow the mutex to the same new address.
func TestMoveParkedMutex(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var first, second *sync.Mutex
		var released bool
		ready := make(chan struct{})
		s.Go("", func(a *schedtest.Actor) {
			first = new(sync.Mutex)
			second = new(sync.Mutex)
			second.Lock()
			close(ready)
			a.Step("drop")
			first = nil
			a.Step("release")
			released = true
			second.Unlock()
		})
		s.Go("", func(*schedtest.Actor) {
			<-ready
			second.Lock()
			if !released {
				panic("waiter entered before release")
			}
			second.Unlock()
		})
		s.Invariant(func() bool { return first == nil || first != second })
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		m.Search(t, schedtest.Options{})
	}
}

func TestRepeatedRootLayout(t *testing.T) {
	type pair struct {
		value *item
		tag   int
	}
	setup := func(s *schedtest.Scenario) {
		var roots [2]pair
		s.Go("move", func(a *schedtest.Actor) {
			for i := 0; i < 3; i++ {
				roots[0] = pair{&item{99}, 0}
				roots[1] = pair{&item{i}, i}
				saved := roots[1]
				roots[0] = pair{}
				if i == 1 {
					roots[1] = pair{}
				}
				a.Step("collect")
				if saved.value.n != i || saved.tag != i {
					panic("lost packed register")
				}
				if i != 1 && roots[1].value != saved.value {
					panic("lost root alias")
				}
			}
		})
	}
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		schedtest.ModelConfig{Mode: mode}.Check(t, setup, schedtest.Options{})
	}
}

// holder keeps two heap references in storage made during setup.
type holder struct {
	mu   sync.Mutex
	a, b *int
}

// swapAndDrop allocates two objects, then only moves references between
// root words. Each drop and swap changes what the heap keeps or the
// canonical layout without allocating. Whether another allocation, which
// always collects, follows a drop depends on the interleaving, so equal
// states only merge if every root write collects.
func swapAndDrop(s *schedtest.Scenario) {
	h := &holder{}
	s.Go("p", func(*schedtest.Actor) {
		h.mu.Lock()
		h.a = new(int)
		h.mu.Unlock()
		h.mu.Lock()
		h.a = nil
		h.mu.Unlock()
	})
	s.Go("q", func(*schedtest.Actor) {
		h.mu.Lock()
		h.b = new(int)
		h.mu.Unlock()
		h.mu.Lock()
		h.a, h.b = h.b, h.a
		h.mu.Unlock()
		h.mu.Lock()
		h.a, h.b = nil, nil
		h.mu.Unlock()
	})
}

// dropLocal keeps an object only in an actor's local variable, then lets
// it die without a heap write. Another actor's allocation, which always
// collects, may come before or after, so equal states only merge if the
// collection after the drop runs.
func dropLocal(s *schedtest.Scenario) {
	h := &holder{}
	n := 0
	s.Go("local", func(*schedtest.Actor) {
		x := new(int)
		*x = 1
		h.mu.Lock()
		n += *x
		h.mu.Unlock()
		h.mu.Lock()
		n++
		h.mu.Unlock()
	})
	s.Go("alloc", func(*schedtest.Actor) {
		h.mu.Lock()
		h.b = new(int)
		h.mu.Unlock()
	})
}

// link is a heap object that refers to another.
type link struct{ next *link }

// dropNext unlinks an object by writing inside another heap object, which
// changes what the heap keeps without touching a setup word.
func dropNext(s *schedtest.Scenario) {
	h := &holder{}
	var head *link
	s.Go("unlink", func(*schedtest.Actor) {
		h.mu.Lock()
		head = &link{next: &link{}}
		h.mu.Unlock()
		h.mu.Lock()
		head.next = nil
		h.mu.Unlock()
	})
	s.Go("alloc", func(*schedtest.Actor) {
		h.mu.Lock()
		h.b = new(int)
		h.mu.Unlock()
	})
}

// TestCollectWithoutAllocation checks the steps that must collect although
// they allocate nothing: a write to a root word or inside a heap object,
// and a step after which an actor no longer holds the only reference to
// an object. A skipped
// collection keeps a stale layout or garbage, which splits equal states.
func TestCollectWithoutAllocation(t *testing.T) {
	// Counted with a collection after every step.
	for _, tt := range []struct {
		name          string
		setup         func(*schedtest.Scenario)
		states, steps int
	}{
		{"root words", swapAndDrop, 23, 36},
		{"local", dropLocal, 11, 17},
		{"dynamic", dropNext, 11, 17},
	} {
		m, err := schedtest.Compile(tt.setup)
		if err != nil {
			t.Fatal(err)
		}
		r, err := m.Explore(schedtest.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if r.States != tt.states || r.Steps != tt.steps {
			t.Errorf("%s: got %d states and %d steps, want %d and %d", tt.name, r.States, r.Steps, tt.states, tt.steps)
		}
	}
}

func TestCollectHandles(t *testing.T) {
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		cfg.Check(t, func(s *schedtest.Scenario) {
			var setups [2]*schedtest.Scenario
			var actors [2]*schedtest.Actor
			s.Go("allocate", func(a *schedtest.Actor) {
				setups[0] = new(schedtest.Scenario)
				a.Step("collect")
				setups[1] = new(schedtest.Scenario)
				if setups[0] == setups[1] || setups[0] == s {
					panic("reused a live scenario")
				}
				for i := range actors {
					actors[i] = new(schedtest.Actor)
					a.Step("collect")
				}
				if actors[0] == actors[1] || actors[0] == a {
					panic("reused a live actor")
				}
			})
		}, schedtest.Options{})
	}
}
