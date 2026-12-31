package search

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// Plan pairs a value machine with its goroutine implementation.
// Setup must recreate the initial state, checks and actors for each path.
type Plan[Snapshot comparable] struct {
	Machine[Snapshot]
	Setup func(*Scheduler, Snapshot, func(Snapshot) error)
}

// Test searches the plan's value machine.
func (p Plan[Snapshot]) Test(t *testing.T, opts Options) Stats {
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
	o.profileNative()
	stats, err := p.replay(t, o)
	ReportRun(t, command.Native, o, stats, err)
	if err != nil {
		t.Fatal(err)
	}
	return stats
}

func (p Plan[Snapshot]) replay(t *testing.T, o Options) (Stats, error) {
	if p.Setup == nil {
		return Stats{}, fmt.Errorf("schedtest: missing replay setup")
	}
	m := reflect.ValueOf(p.Machine)
	for _, row := range MachineHooks {
		if row.Use&notInPlan != 0 && !m.FieldByName(row.Name).IsZero() {
			return Stats{}, fmt.Errorf("schedtest: replay with goroutines cannot check %s", row.Name)
		}
	}
	if len(p.bind.Goals) > 0 {
		return Stats{}, fmt.Errorf("schedtest: replay with goroutines cannot check Cover")
	}
	stats, err := RunScenario(t, func(r *Scheduler) {
		if p.CheckTransition == nil && p.Eventually == nil && p.Terminal == nil {
			p.Setup(r, p.Initial, p.Check)
			return
		}
		current := p.Initial
		if p.Eventually != nil {
			r.progress = func() bool { return p.Eventually(current) }
		}
		if p.Terminal != nil {
			r.final = func() error { return p.Terminal(current) }
		}
		before := p.Initial
		var choice Choice
		p.Setup(r, p.Initial, func(s Snapshot) error {
			current = s
			return p.checkStep(before, choice, s)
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
	if f, ok := Find[*Failure](err); ok {
		p.diagnose(f, o, false)
	}
	return stats, err
}
