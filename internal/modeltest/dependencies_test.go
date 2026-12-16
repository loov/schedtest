package modeltest

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// TestDependencies checks reduction against full exploration for shared
// operations with different dependency patterns.
func TestDependencies(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"channel": func(s *schedtest.Scenario) {
			c := make(chan int, 1)
			s.Go("", func(*schedtest.Actor) { c <- 1; close(c) })
			s.Go("", func(*schedtest.Actor) {
				if <-c != 1 {
					panic("lost send")
				}
			})
		},
		"select": func(s *schedtest.Scenario) {
			c := make(chan int)
			s.Go("", func(*schedtest.Actor) {
				select {
				case <-c:
				default:
				}
				<-c
			})
			s.Go("", func(*schedtest.Actor) { close(c) })
		},
		"map": func(s *schedtest.Scenario) {
			m := make(map[int]int)
			s.Go("", func(*schedtest.Actor) { m[1] = 7 })
			s.Go("", func(*schedtest.Actor) { m[2] = 9 })
			s.Go("", func(*schedtest.Actor) {
				if len(m) == 2 {
					clear(m)
				}
			})
		},
		"writer": func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			var n int
			s.Go("", func(*schedtest.Actor) {
				mu.RLock()
				if n > 1 {
					panic("duplicate write")
				}
				mu.RUnlock()
			})
			s.Go("", func(*schedtest.Actor) { mu.Lock(); n++; mu.Unlock() })
		},
		"wait": func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			wg.Add(1)
			s.Go("", func(*schedtest.Actor) { wg.Done() })
			s.Go("", func(*schedtest.Actor) { wg.Wait() })
		},
		"once": func(s *schedtest.Scenario) {
			var once sync.Once
			var n int
			s.Group("do", 2, func(*schedtest.Actor) {
				once.Do(func() { n++ })
				if n != 1 {
					panic("once")
				}
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []schedtest.Options{{Verify: true, Reduction: schedtest.ReductionDPOR}, {Verify: true, Reduction: schedtest.ReductionPartialOrder}} {
				m.Search(t, opts)
			}
			if m.Canonical != nil {
				m.Search(t, schedtest.Options{Verify: true, Reduction: schedtest.ReductionDPOR, Symmetry: true})
			}
			if name == "map" {
				a, b := m.Access(m.Initial, 0), m.Access(m.Initial, 1)
				if a.Unknown || b.Unknown || a.Write == 0 || b.Write == 0 || a.Write&b.Write != 0 {
					t.Fatal(a, b)
				}
			}
		})
	}
}

// TestPaddedAtomicAccess checks that stores to distant counters have disjoint
// write masks and no read dependencies.
func TestPaddedAtomicAccess(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var cells [65]atomic.Int64
		s.Go("", func(*schedtest.Actor) { cells[0].Store(1) })
		s.Go("", func(*schedtest.Actor) { cells[64].Store(1) })
	})
	if err != nil {
		t.Fatal(err)
	}
	state := m.Initial
	for i := range 2 {
		state = m.Resume(state, schedtest.Choice{Actor: i})
	}
	x, y := m.Access(state, 0), m.Access(state, 1)
	if x.Write == 0 || y.Write == 0 || x.Write&y.Write != 0 || x.Read|y.Read != 0 {
		t.Fatal(x, y)
	}
	m.Search(t, schedtest.Options{Verify: true, Reduction: schedtest.ReductionDPOR})
}
