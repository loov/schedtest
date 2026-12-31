package mutex

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

func blocked[S comparable](t *testing.T, m schedtest.Machine[S], opts schedtest.Options) []schedtest.Choice {
	t.Helper()
	_, err := m.Explore(opts)
	var f *schedtest.Failure
	if !errors.As(err, &f) || f.Cause != schedtest.Deadlock(0) {
		t.Fatal(opts, err)
	}
	return f.Path
}

func TestCycleDeadlock(t *testing.T) {
	m := snapshot_Cycle_machineSSA()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		path := blocked(t, m, opts)
		s := m.Initial
		for _, c := range path {
			s = m.Resume(s, c)
		}
		if !s.Shared.X0 || !s.Shared.X1 || m.Terminal(s) != schedtest.Deadlock(0) {
			t.Fatal(path, s)
		}
		for id := range m.Actors {
			if _, n := m.Offer(s, id); n != 0 {
				t.Fatal(path, id, n)
			}
		}
	}
	if _, err := m.Explore(schedtest.Options{Schedule: "0,0,0,1,1,1"}); err != nil {
		t.Fatal(err)
	}
}

func TestCycleReplay(t *testing.T) {
	f := snapshot_Cycle_machineSSA()
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := schedtest.ManagedFixture(cfg, Cycle)
		if err != nil {
			t.Fatal(err)
		}
		a, b := blocked(t, m, schedtest.Options{}), blocked(t, f, schedtest.Options{})
		if got := blocked(t, f, schedtest.Options{Schedule: schedtest.Schedule(a)}); !slices.Equal(a, got) {
			t.Fatal(a, got)
		}
		if got := blocked(t, m, schedtest.Options{Schedule: schedtest.Schedule(b)}); !slices.Equal(b, got) {
			t.Fatal(b, got)
		}
	}
}
