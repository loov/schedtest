package boundary_test

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseRWMutex(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, input := range []int{1, 2} {
			m, err := schedtest.CompileCase(input, func(s *schedtest.Scenario, n int) {
				var mu sync.RWMutex
				var total int
				s.Go("writer", func(a *schedtest.Actor) {
					mu.Lock()
					defer mu.Unlock()
					total += n
					a.Step("hold")
					total += n
				})
				s.Go("reader", func(*schedtest.Actor) {
					mu.RLock()
					defer mu.RUnlock()
					if total == n {
						panic("partial update")
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.Explore(schedtest.Options{Exhaustive: true})
			if err != nil || !got.Complete || got.Runs != 7 {
				t.Fatal(input, got, err)
			}
		}
	})
}
