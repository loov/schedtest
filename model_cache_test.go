package schedtest

import (
	"context"
	"testing"
)

// TestLaneCacheContexts checks that the lane walk does not cache steps when
// the scenario uses contexts. Cancellation writes context words outside
// the stepping actor's recorded reads and writes, so a cached step would
// replay without them.
func TestLaneCacheContexts(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		slots := make([]int, 2)
		ctx, cancel := context.WithCancel(context.Background())
		for id := range 2 {
			s.Go("worker", func(*Actor) {
				if ctx.Err() == nil {
					slots[id]++
				}
				cancel()
			})
		}
		s.Go("stop", func(*Actor) { cancel() })
		Lanes(s, 0, slots)
	})
	if err != nil {
		t.Fatal(err)
	}
	walk := m.model.laneWalk()
	if walk.startTogether() {
		t.Fatal("lane walk caches steps of a scenario with contexts")
	}
}
