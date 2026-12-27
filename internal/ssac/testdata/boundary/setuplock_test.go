package boundary_test

import (
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

// A writer can announce itself against a reader acquired during
// setup. The reader's deferred release must then enable that writer.
func TestCaseSetupLock(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, input := range []int{3, 7} {
			m, err := st.CompileCase(input, func(s *st.Scenario, n int) {
				var mu sync.RWMutex
				mu.RLock()
				var value int
				s.Go("release", func(*st.Actor) {
					defer mu.RUnlock()
					value = n
				})
				s.Go("writer", func(*st.Actor) {
					mu.Lock()
					if value != n {
						panic("writer ran before setup reader released")
					}
					mu.Unlock()
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			writer := st.Choice{Actor: 1}
			announced := m.Resume(m.Resume(m.Initial, writer), writer)
			if _, count := m.Offer(announced, 1); count != 0 {
				t.Fatal("writer enabled before release")
			}
			released := m.Resume(announced, st.Choice{Actor: 0})
			if _, count := m.Offer(released, 1); count != 1 {
				t.Fatal("writer blocked after release")
			}
			for _, opts := range []st.Options{{Exhaustive: true}, {Compact: true, Audit: true}} {
				got, err := m.Explore(opts)
				if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 3 {
					t.Fatal(input, got, err)
				}
			}
		}
	})
}
