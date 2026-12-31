package boundary_test

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// A writer can resume twice at one Lock. Its choice and the address
// selected before the first resume must survive the announcement.
func TestCaseRWFrame(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			var state struct {
				mu     sync.RWMutex
				values [2]int
				index  int
			}
			s.Go("reader", func(a *schedtest.Actor) {
				state.mu.RLock()
				a.Step("hold")
				state.mu.RUnlock()
			})
			s.Go("writer", func(a *schedtest.Actor) {
				i := a.Choose("index", 2)
				state.index = i
				p := &state.values[i]
				mu := &state.mu
				mu.Lock()
				defer mu.Unlock()
				*p = 11 + i
				if i != state.index || state.values[i] != 11+i || state.values[1-i] != 0 {
					panic("wrong slot")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []schedtest.Options{
			{Schedule: "0,0,1,1.1,1,0,1"},
			{Compact: true, Audit: true},
			{Exhaustive: true},
			{Reduction: schedtest.ReductionPartialOrder, Verify: true},
			{Reduction: schedtest.ReductionDynamicOrder, Verify: true},
			{Reduction: schedtest.ReductionDPOR, Verify: true},
		} {
			if _, err := m.Explore(opts); err != nil {
				t.Fatal(opts, err)
			}
		}
	})
}
