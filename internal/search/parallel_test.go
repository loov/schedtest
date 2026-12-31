package search

import (
	"errors"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestWorkers compares serial and parallel coverage and counts one trace per
// completed run.
func TestWorkers(t *testing.T) {
	m := Machine[uint64]{Actors: 8,
		Offer: func(s uint64, i int) (string, int) {
			if s&(1<<i) == 0 {
				return "set", 1
			}
			return "", 0
		},
		Resume: func(s uint64, c Choice) uint64 { return s | 1<<c.Actor },
		Access: func(s uint64, id int) Access { return Access{Write: 1 << id} },
	}
	want := m.Search(t, Options{})
	var traces int
	got := m.Search(t, Options{Workers: 4, Trace: func(p []Choice) { traces++ }})
	if want != got || traces != got.Runs {
		t.Fatal(want, got, traces)
	}
	if st := m.Search(t, Options{Workers: 3, Reduction: ReductionPartialOrder}); st.States != 255 || st.Steps != 255 {
		t.Fatal(st)
	}
	if st := m.Search(t, Options{Workers: 3, MaxRuns: 20}); st.Complete || st.Runs != 20 {
		t.Fatal(st)
	}
	m.Check = func(s uint64) error {
		if s == 123 {
			return Violation("123")
		}
		return nil
	}
	_, err := m.Explore(Options{Workers: 4})
	var f *Failure
	if !errors.As(err, &f) || !errors.Is(err, Violation("123")) || len(f.Path) != 6 {
		t.Fatal(err)
	}
	m.Check = func(s uint64) error { panic("oops") }
	_, err = m.Explore(Options{Workers: 4})
	if err == nil || !strings.Contains(err.Error(), "oops") {
		t.Fatal(err)
	}
}

// TestSharedStateIDs checks that workers agree on visited states even when
// numeric IDs span many pages.
func TestSharedStateIDs(t *testing.T) {
	m := Machine[uint32]{bind: Bindings[uint32]{StateID: func(s uint32) uint32 { return s }}, Actors: 8,
		Offer: func(s uint32, i int) (string, int) {
			if s&(1<<(i*4)) == 0 {
				return "set", 1
			}
			return "", 0
		},
		Resume: func(s uint32, c Choice) uint32 { return s | 1<<(c.Actor*4) },
	}
	want := m.Search(t, Options{})
	if want.States != 255 {
		t.Fatal(want)
	}
	if got := m.Search(t, Options{Workers: 4}); got != want {
		t.Fatal(got, want)
	}
}

// TestWorkersOverlap checks that workers run callbacks concurrently, which
// the other tests cannot tell apart from a serial search.
func TestWorkersOverlap(t *testing.T) {
	if runtime.GOMAXPROCS(0) < 2 {
		t.Skip("parallel search needs GOMAXPROCS of at least 2")
	}
	var active, most atomic.Int32
	m := Machine[uint64]{Actors: 8,
		Offer: func(s uint64, i int) (string, int) {
			if s&(1<<i) == 0 {
				return "set", 1
			}
			return "", 0
		},
		Resume: func(s uint64, c Choice) uint64 { return s | 1<<c.Actor },
		Check: func(uint64) error {
			n := active.Add(1)
			for {
				prev := most.Load()
				if n <= prev || most.CompareAndSwap(prev, n) {
					break
				}
			}
			time.Sleep(100 * time.Microsecond)
			active.Add(-1)
			return nil
		},
	}
	if st := m.Search(t, Options{Workers: 4}); !st.Complete || most.Load() < 2 {
		t.Fatal(st, most.Load())
	}
}

// TestForkKeepsDone checks that a worker that takes over a revisited state
// skips the actors that an earlier visit explored, but only at that state.
// They are not asleep, so they run again below it.
func TestForkKeepsDone(t *testing.T) {
	m := twoWriters()
	m.Access = func(s [2]int, i int) Access { return Access{Write: 1 << i} }
	for actor := range 2 {
		p := new(Pool)
		first, second := map[int]bool{}, map[int]bool{}
		x := traversal[[2]int]{pool: p, machine: m, sleeps: map[[2]int]uint64{}}
		x.idle = make(chan *traversal[[2]int], 1)
		x.idle <- nil
		x.opts = Options{Reduction: ReductionPartialOrder, MaxSteps: 10}
		x.opts.Trace = func(path []Choice) {
			first[path[0].Actor] = true
			for _, c := range path[1:] {
				second[c.Actor] = true
			}
		}
		if !x.fork(&m.Initial, 0, 1<<actor) {
			t.Fatal("no free worker")
		}
		p.wg.Wait()
		if p.Err != nil || first[actor] || !first[1-actor] || !second[actor] {
			t.Errorf("actor %d done: explored %v, then %v, %v", actor, first, second, p.Err)
		}
	}
}
func TestForkBusy(t *testing.T) {
	x := traversal[tableState]{pool: new(Pool)}
	var state tableState
	if n := testing.AllocsPerRun(25, func() {
		if x.fork(&state, 0, 0) {
			t.Fatal("no worker available")
		}
	}); n != 0 {
		t.Errorf("busy fork allocated %.0f times", n)
	}
}
func TestSerialWorkersProgress(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	m := twoWriters()
	m.Eventually = func(s [2]int) bool { return s == [2]int{2, 2} }
	resume := m.Resume
	calls := 0
	m.Resume = func(s [2]int, c Choice) [2]int { calls++; return resume(s, c) }
	if st := m.Search(t, Options{Workers: 2}); st.Steps != calls {
		t.Fatalf("%d calls for %d steps", calls, st.Steps)
	}
}
