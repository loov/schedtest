package modeltest

import (
	"testing"

	"github.com/loov/schedtest"
)

// A probe can keep the reader asleep when setting flag commutes with the
// reader. Its next step now also reads enabled, so the writer must wake it.
func TestSleepAfterProbe(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var flag, enabled bool
		ch := make(chan int)
		s.Go("reader", func(a *schedtest.Actor) {
			if flag && enabled {
				a.Fatal("enabled")
			}
		})
		s.Go("select", func(*schedtest.Actor) {
			flag = true
			select {
			case <-ch:
			default:
			}
			flag = false
		})
		s.Go("writer", func(*schedtest.Actor) {
			if flag {
				enabled = true
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, opts := range []schedtest.Options{{Schedule: "1,2,0"}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}} {
		_, err = m.Explore(opts)
		if _, ok := err.(*schedtest.Failure); !ok {
			t.Fatalf("%+v: %v", opts, err)
		}
	}
}
