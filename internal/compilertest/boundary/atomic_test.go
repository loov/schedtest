package boundary_test

import (
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseAtomic(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, start := range []int32{0, -1, 2147483647} {
			m, err := schedtest.CompileCase(start, func(s *schedtest.Scenario, n int32) {
				var x atomic.Int32
				x.Store(n)
				s.Group("bump", 2, func(*schedtest.Actor) { x.Add(1) })
				s.Invariant(func() bool {
					v := x.Load()
					return v == n || v == n+1 || v == n+2
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []schedtest.Options{{Exhaustive: true}, {Compact: true, Audit: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
				stats, err := m.Explore(opts)
				if err != nil || !stats.Complete || opts.Exhaustive && stats.Runs != 6 {
					t.Fatal(start, stats, err)
				}
			}
		}
	})
}
