package boundary_test

import (
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseWaitGroup(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			var wg sync.WaitGroup
			wg.Add(2)
			done := make(chan struct{}, 2)
			s.Group("writer", 2, func(*schedtest.Actor) { defer wg.Done(); done <- struct{}{} })
			s.Go("reader", func(*schedtest.Actor) {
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
		for _, opts := range []schedtest.Options{{Exhaustive: true}, {Compact: true, Audit: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
			stats, err := m.Explore(opts)
			if err != nil || !stats.Complete || opts.Exhaustive && stats.Runs != 30 {
				t.Fatal(stats, err)
			}
		}
	})
}
