package modeltest

import (
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// heldLanes registers interchangeable workers from actor first on, so that
// the scenario can use symmetry.
func heldLanes(s *schedtest.Scenario, first int) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	schedtest.Lanes(s, first, slots)
}

// TestLaneHeldLocks checks lock order and Held contracts under symmetry. The
// lane walk reuses steps, and a step depends on the locks its actor holds.
func TestLaneHeldLocks(t *testing.T) {
	for name, tt := range map[string]struct {
		setup func(*schedtest.Scenario)
		want  string
	}{
		"order": {func(s *schedtest.Scenario) {
			var plain sync.Mutex
			var a account
			var l ledger
			s.Go("locks", func(actor *schedtest.Actor) {
				if actor.Choose("lock", 2) == 0 {
					plain.Lock()
				} else {
					a.mu.Lock()
				}
				actor.Step("same step")
				l.mu.Lock()
			})
			heldLanes(s, 1)
		}, "took modeltest.ledger.mu while holding modeltest.account.mu"},
		"held": {func(s *schedtest.Scenario) {
			var plain sync.Mutex
			q := &boundedQueue{}
			s.Go("locks", func(actor *schedtest.Actor) {
				if actor.Choose("lock", 2) == 0 {
					q.mu.Lock()
				} else {
					plain.Lock()
				}
				actor.Step("same step")
				q.lenLocked()
			})
			heldLanes(s, 1)
		}, "requires"},
		// The second actor releases a lock that the first one took. Reusing
		// that step has to release it as well.
		"released": {func(s *schedtest.Scenario) {
			var a account
			var l ledger
			var locked, released bool
			s.Go("locks", func(actor *schedtest.Actor) {
				a.mu.Lock()
				locked = true
				actor.Step("one")
				actor.Step("two")
				if released {
					l.mu.Lock()
					l.mu.Unlock()
				}
			})
			s.Go("unlocks", func(*schedtest.Actor) {
				if locked {
					a.mu.Unlock()
					released = true
				}
			})
			heldLanes(s, 2)
		}, ""},
	} {
		m, err := schedtest.Compile(tt.setup)
		if err != nil {
			t.Error(name, err)
			continue
		}
		for _, o := range []schedtest.Options{{}, {Symmetry: true}, {Symmetry: true, Workers: 2}} {
			_, err := m.Explore(o)
			if (err == nil) != (tt.want == "") || err != nil && !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%s %+v: %v", name, o, err)
			}
		}
	}
}

// Both workers stop at the same TryLock or Unlock instruction with and
// without the internal writer mutex. A saved lane must distinguish them.
func TestLaneWriterMutex(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.RWMutex
		slots := make([]bool, 2)
		for id := range worker(2) {
			s.Go("worker", func(*schedtest.Actor) {
				if mu.TryLock() {
					defer mu.Unlock()
					slots[id] = true
				} else if mu.TryRLock() {
					mu.RUnlock()
				}
			})
		}
		schedtest.Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	full := m.Search(t, schedtest.Options{})
	reduced := m.Search(t, schedtest.Options{Symmetry: true, Verify: true})
	if reduced.States >= full.States {
		t.Fatal(full, reduced)
	}
}
