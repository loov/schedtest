package machine_test

import (
	"testing"

	"github.com/loov/schedtest/machine"
	"github.com/loov/schedtest/native"
)

// TestPlanExhaustive checks that machine.Plan.Test passes Exhaustive through, so
// the search follows every path even after states merge.
func TestPlanExhaustive(t *testing.T) {
	p := machine.Plan[int]{Machine: machine.Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s < 2 {
				return "same", 2
			}
			return "", 0
		},
		Resume: func(s int, c machine.Choice) int { return s + 1 },
	}}
	if stats := p.Test(t, machine.Options{}); stats.Runs != 3 {
		t.Fatal(stats)
	}
	if stats := p.Test(t, machine.Options{Exhaustive: true}); stats.Runs != 4 {
		t.Fatal(stats)
	}
}

// TestPlanReplayEventually checks that Replay evaluates Eventually on the
// snapshot passed to the check callback, not only on the initial state.
func TestPlanReplayEventually(t *testing.T) {
	p := machine.Plan[int]{
		Machine: machine.Machine[int]{Actors: 1,
			Offer: func(s, i int) (string, int) {
				if s == 0 {
					return "finish", 1
				}
				return "", 0
			},
			Resume:     func(int, machine.Choice) int { return 1 },
			Eventually: func(s int) bool { return s == 1 },
		},
		Setup: func(r *native.Scheduler, initial int, check func(int) error) {
			state := initial
			r.Go(func(a *native.Actor) {
				if a.Step("finish") {
					state = 1
				}
			})
			r.Check = func() error { return check(state) }
		},
	}
	if stats := p.Replay(t, machine.Options{}); stats.Runs != 1 {
		t.Fatal(stats)
	}
}
