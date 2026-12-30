package caseinput

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	st "github.com/loov/schedtest"
)

type lockAlias = sync.Mutex

type innerLocks struct {
	Mu lockAlias
	RW sync.RWMutex
	WG sync.WaitGroup
}

type syncInput struct {
	Before int
	Locks  innerLocks
	Once   sync.Once
	At     time.Time
	Count  atomic.Int64
	Flag   atomic.Bool
	After  int
}

// Copies of the case pointer in a helper and a closure share one
// set of model slots. Neither search should mutate the caller's lock.
func syncWorkers(s *st.Scenario, x *syncInput) {
	alias := x
	s.Group("worker", 2, func(a *st.Actor) {
		alias.Locks.Mu.Lock()
		x.After++
		x.Count.Add(1)
		alias.Locks.Mu.Unlock()
	})
	s.Invariant(func() bool { return x.Before == 3 && alias.After >= 5 && alias.After <= 7 && x.Count.Load() <= 2 })
}

func syncSetup(s *st.Scenario, x *syncInput) { syncWorkers(s, x) }
func emptySync(s *st.Scenario, x *syncInput) {}

func TestModelSyncInput(t *testing.T) { testSyncInput(t) }
func TestSyncInput(t *testing.T)      { st.Run(t, testSyncInput) }

func testSyncInput(t *testing.T) {
	for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
		x := &syncInput{Before: 3, After: 5}
		for range 2 {
			m, err := st.CompileCaseWithConfig(st.ModelConfig{Mode: mode}, x, syncSetup)
			if err != nil {
				t.Fatal(mode, err)
			}
			x.After = 100
			reductions := []st.Reduction{st.ReductionNone}
			if mode == st.ModelOptimized {
				reductions = append(reductions, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR)
			}
			for _, r := range reductions {
				stats, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
				if err != nil || !stats.Complete {
					t.Fatal(mode, r, stats, err)
				}
			}
			if x.After != 100 || x.Count.Load() != 0 || !x.Locks.Mu.TryLock() {
				t.Fatal("input changed")
			}
			x.Locks.Mu.Unlock()
			x.After = 5
		}
	}
	m, err := st.CompileCase(new(syncInput), setOnce)
	if err != nil {
		t.Fatal(err)
	}
	if stats, err := m.Explore(st.Options{Exhaustive: true}); err != nil || !stats.Complete || stats.Runs != 26 {
		t.Fatal(stats, err)
	}
	for _, setup := range []func(*st.Scenario, *syncInput){syncSetup, emptySync, setOnce} {
		for _, tc := range []struct {
			name string
			set  func(*syncInput)
		}{
			{"sync.Mutex", func(x *syncInput) { x.Locks.Mu.Lock() }},
			{"sync.RWMutex", func(x *syncInput) { x.Locks.RW.RLock() }},
			{"sync.WaitGroup", func(x *syncInput) { x.Locks.WG.Add(1) }},
			{"sync.Once", func(x *syncInput) { x.Once.Do(func() {}) }},
			{"time.Time", func(x *syncInput) { x.At = time.Unix(1, 0) }},
			{"sync/atomic.Int64", func(x *syncInput) { x.Count.Store(1) }},
			{"sync/atomic.Bool", func(x *syncInput) { x.Flag.Store(true) }},
		} {
			// An instruction limit selects managed frames. Both paths must
			// identify the library type even when the field uses an alias.
			for _, cfg := range []st.ModelConfig{{}, {MaxInstructions: 10000}} {
				x := new(syncInput)
				tc.set(x)
				_, err := st.CompileCaseWithConfig(cfg, x, setup)
				if err == nil || !strings.Contains(err.Error(), tc.name+" must be the zero value") {
					t.Fatalf("%s (MaxInstructions=%d): %v", tc.name, cfg.MaxInstructions, err)
				}
			}
		}
	}
	if _, err := st.CompileCase(new(syncInput), emptySync); err == nil || !strings.Contains(err.Error(), "scenario registered no actors") {
		t.Fatal(err)
	}
}

func timeUse(s *st.Scenario, x *syncInput) {
	s.Go("time", func(*st.Actor) { _ = x.At.IsZero() })
}

func setOnce(s *st.Scenario, x *syncInput) {
	s.Group("worker", 2, func(*st.Actor) {
		x.Once.Do(func() { x.Count.Add(1) })
		if x.Count.Load() != 1 {
			panic("once returned early")
		}
	})
}

func onceRebind(s *st.Scenario, x *syncInput) {
	s.Go("actor", func(*st.Actor) {
		x.Once.Do(func() { x = nil })
	})
}
