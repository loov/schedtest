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
