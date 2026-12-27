package boundary_test

import (
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

func TestCaseRWMutex(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, input := range []int{1, 2} {
			m, err := st.CompileCase(input, func(s *st.Scenario, n int) {
				var mu sync.RWMutex
				var total int
				s.Go("writer", func(a *st.Actor) {
					mu.Lock()
					defer mu.Unlock()
					total += n
					a.Step("hold")
					total += n
				})
				s.Go("reader", func(*st.Actor) {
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
			got, err := m.Explore(st.Options{Exhaustive: true})
			if err != nil || !got.Complete || got.Runs != 7 {
				t.Fatal(input, got, err)
			}
		}
	})
}
