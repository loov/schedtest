package modeltest

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// TestLoopLocal checks that a struct local declared inside a loop reuses its
// stack slot, so the loop returns to states it has already visited.
func TestLoopLocal(t *testing.T) {
	type pair struct{ a, b int }
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		n := 0
		s.Go("loop", func(*schedtest.Actor) {
			for {
				var p pair
				mu.Lock()
				p.a = n
				mu.Unlock()
				n = p.a + p.b
			}
		})
		s.Go("other", func(*schedtest.Actor) {
			mu.Lock()
			n = 1
			mu.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	stats, err := m.Explore(schedtest.Options{MaxSteps: 200})
	if err != nil || !stats.Complete || stats.States > 20 {
		t.Fatalf("%+v %v", stats, err)
	}
}
