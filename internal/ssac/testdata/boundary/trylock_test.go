package boundary_test

import (
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

func TestCaseTryLock(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, x := range []int{1, 7} {
			m, err := st.CompileCase(x, func(s *st.Scenario, n int) {
				var mu sync.RWMutex
				var value int
				s.Go("read", func(a *st.Actor) {
					mu.RLock()
					before := value
					a.Step("hold")
					if before != value {
						panic("write during read")
					}
					mu.RUnlock()
				})
				s.Go("write", func(a *st.Actor) {
					if !mu.TryLock() {
						a.Step("miss")
						return
					}
					defer mu.Unlock()
					value = n
					a.Step("write")
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []st.Options{{Exhaustive: true}, {Compact: true, Audit: true}} {
				got, err := m.Explore(opts)
				if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 44 {
					t.Fatal(x, opts, got, err)
				}
			}
		}
	})
}
