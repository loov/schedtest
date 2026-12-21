package schedtest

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
	m := Machine[uint32]{Actors: 8, stateID: func(s uint32) uint32 { return s },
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
// skips the actors that an earlier visit explored.
func TestForkKeepsDone(t *testing.T) {
	m := twoWriters()
	for _, done := range []uint64{0, 1, 2} {
		p := &pool{slots: make(chan struct{}, 1)}
		first := map[int]bool{}
		x := traversal[[2]int]{pool: p, machine: m, seen: map[[2]int]struct{}{}}
		x.opts = Options{MaxSteps: 10, Trace: func(path []Choice) { first[path[0].Actor] = true }}
		if !x.fork(m.Initial, 0, done) {
			t.Fatal("no free worker")
		}
		p.wg.Wait()
		if p.err != nil || first[0] == (done&1 != 0) || first[1] == (done&2 != 0) {
			t.Errorf("done %b: explored %v, %v", done, first, p.err)
		}
	}
}
