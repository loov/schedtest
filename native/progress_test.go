package native

import (
	"errors"
	"testing"
)

// TestEventualScenario checks eventual conditions on both satisfying and
// failing scenarios.
func TestEventualScenario(t *testing.T) {
	for _, satisfy := range []bool{false, true} {
		_, err := ExploreScheduler(t, func(r *Scheduler) {
			s := Scenario{r}
			var ran bool
			s.Go("actor", func(a *Actor) { a.Step("run"); ran = satisfy })
			s.Eventually(func() bool { return ran })
		}, Options{})
		if (err == nil) != satisfy {
			t.Fatal(satisfy, err)
		}
	}
}

// Alternating forever needs unbounded preemptions. Any other choice
// satisfies Eventually, even if the state has already repeated.
func TestNativeBoundedProgress(t *testing.T) {
	setup := func(s *Scenario) {
		turn, done := 0, false
		s.Eventually(func() bool { return done })
		s.State = func(st *State) { st.Int(turn); st.Bool(done) }
		for range 2 {
			s.Scheduler.Go(func(a *Actor) {
				for a.Step("tick") {
					if done || a.Index() != turn {
						done = true
						return
					}
					turn = 1 - turn
				}
			})
		}
	}
	for _, opts := range []Options{{PreemptionBound: new(0)}, {PreemptionBound: new(1), Exact: true}, {PreemptionBound: new(3), Iterative: true}} {
		stats, err := Explore(t, setup, opts)
		if err != nil || !stats.BoundComplete {
			t.Errorf("bound %d: complete %t, %v", *opts.PreemptionBound, stats.BoundComplete, err)
		}
	}
	var cycle ProgressError
	if _, err := Explore(t, setup, Options{}); !errors.As(err, &cycle) || cycle.CycleStart < 0 {
		t.Fatal(err)
	}
	_, err := Explore(t, func(s *Scenario) {
		s.State = func(*State) {}
		s.Eventually(func() bool { return false })
		s.Scheduler.Go(func(a *Actor) {
			for a.Step("tick") {
			}
		})
	}, Options{PreemptionBound: new(0)})
	if !errors.As(err, &cycle) || cycle.CycleStart < 0 {
		t.Fatal(err)
	}
}
