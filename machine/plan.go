package machine

import (
	"fmt"
	"testing"

	"github.com/loov/schedtest/internal/command"
	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/native"
)

// Plan pairs a machine with a goroutine implementation. Setup must
// recreate the initial state, checks and actors for each path.
type Plan[S comparable] struct {
	Machine[S]
	Setup func(*native.Scheduler, S, func(S) error)
}

// Test searches the plan's value machine.
func (p Plan[S]) Test(t *testing.T, opts Options) Stats {
	t.Helper()
	return p.Search(t, opts)
}

// Replay runs the actors registered by Setup as goroutines in a fresh
// synctest bubble for each path. Set Options.Schedule to run just one path. It
// checks the plan's Check, CheckTransition, Terminal and Eventually on the
// snapshots that Setup passes to its check callback, and refuses a plan
// with Responses.
func (p Plan[Snapshot]) Replay(t *testing.T, o Options) Stats {
	t.Helper()
	search.ProfileNative(&o)
	stats, err := p.replay(t, o)
	search.ReportRun(t, command.Native, o, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

func (p Plan[Snapshot]) replay(t *testing.T, o Options) (Stats, error) {
	if p.Setup == nil {
		return Stats{}, fmt.Errorf("schedtest: missing replay setup")
	}
	m := p.engine()
	if err := search.CheckPlan(&m); err != nil {
		return Stats{}, err
	}
	stats, err := native.ExploreScheduler(t, func(r *native.Scheduler) {
		if p.CheckTransition == nil && p.Eventually == nil && p.Terminal == nil {
			p.Setup(r, p.Initial, p.Check)
			return
		}
		current := p.Initial
		if p.Eventually != nil {
			r.Progress = func() bool { return p.Eventually(current) }
		}
		if p.Terminal != nil {
			r.Terminal = func() error { return p.Terminal(current) }
		}
		before := p.Initial
		var choice Choice
		p.Setup(r, p.Initial, func(s Snapshot) error {
			current = s
			return search.CheckStep(&m, before, choice, s)
		})
		if p.CheckTransition == nil {
			return
		}
		observe := r.Before
		r.Before = func(c Choice) {
			before, choice = current, c
			if observe != nil {
				observe(c)
			}
		}
	}, o)
	if f, ok := search.Find[*Failure](err); ok {
		search.DiagnosePlan(&m, f, o)
	}
	return stats, err
}
