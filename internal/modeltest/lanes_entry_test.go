package modeltest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// TestEntryAfterOtherActor checks that starting lane entries together, with
// an actor outside the lanes registered first, still reaches the schedule
// where that actor runs before every worker.
func TestEntryAfterOtherActor(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 3)
		var mu sync.Mutex
		var done bool
		s.Go("first", func(*schedtest.Actor) { mu.Lock(); done = true; mu.Unlock() })
		for id := range worker(3) {
			s.Go("worker", func(*schedtest.Actor) {
				mu.Lock()
				slots[id]++
				if done && slots[0]+slots[1]+slots[2] == 1 {
					panic("first ran alone")
				}
				mu.Unlock()
			})
		}
		schedtest.Lanes(s, 1, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{Symmetry: true, Reduction: schedtest.ReductionPartialOrder})
	if err == nil || !strings.Contains(err.Error(), "first ran alone") {
		t.Fatal(err)
	}
}

// TestEntryAfterWrite checks that the worker with the empty slot can start
// first, after another actor wrote to one slot. Workers with equal slots start
// in registration order only because they are alike.
func TestEntryAfterWrite(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		slots := make([]int, 2)
		started := false
		for id := range worker(2) {
			s.Go("worker", func(*schedtest.Actor) {
				if !started && slots[id] == 0 && slots[0]+slots[1] == 1 {
					panic("empty first")
				}
				started = true
			})
		}
		s.Go("writer", func(a *schedtest.Actor) { slots[a.Choose("slot", 2)] = 1 })
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	// Wrapping a callback forces the general search with persistent IDs.
	snapshots, check := m, m.Check
	snapshots.Check = func(s schedtest.ModelState) error { return check(s) }
	for name, m := range map[string]schedtest.Machine[schedtest.ModelState]{"walk": m, "snapshots": snapshots} {
		for _, verify := range []bool{false, true} {
			_, err := m.Explore(schedtest.Options{Symmetry: true, Verify: verify})
			if err == nil || !strings.Contains(err.Error(), "empty first") || strings.Contains(err.Error(), "missed") {
				t.Errorf("%s verify=%v: %v", name, verify, err)
			}
		}
	}
}
