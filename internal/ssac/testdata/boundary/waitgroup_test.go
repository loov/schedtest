package boundary_test

import (
	"sync"
	"testing"

	st "github.com/loov/schedtest"
)

func TestCaseWaitGroup(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		m, err := st.Compile(func(s *st.Scenario) {
			var wg sync.WaitGroup
			wg.Add(2)
			done := make(chan struct{}, 2)
			s.Group("writer", 2, func(*st.Actor) { defer wg.Done(); done <- struct{}{} })
			s.Go("reader", func(*st.Actor) {
				wg.Wait()
				if len(done) != 2 {
					panic("wait returned early")
				}
				<-done
				<-done
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []st.Options{{Exhaustive: true}, {Compact: true, Audit: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
			stats, err := m.Explore(opts)
			if err != nil || !stats.Complete || opts.Exhaustive && stats.Runs != 30 {
				t.Fatal(stats, err)
			}
		}
	})
}
