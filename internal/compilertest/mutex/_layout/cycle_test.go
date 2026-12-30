package mutex

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func blocked[S comparable](t *testing.T, m st.Machine[S], opts st.Options) []st.Choice {
	t.Helper()
	_, err := m.Explore(opts)
	var f *st.Failure
	if !errors.As(err, &f) || f.Cause != st.Deadlock(0) {
		t.Fatal(opts, err)
	}
	return f.Path
}

func TestCycleDeadlock(t *testing.T) {
	m := snapshot_Cycle_machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		path := blocked(t, m, opts)
		s := m.Initial
		for _, c := range path {
			s = m.Resume(s, c)
		}
		if !s.Shared.X0 || !s.Shared.X1 || m.Terminal(s) != st.Deadlock(0) {
			t.Fatal(path, s)
		}
		for id := range m.Actors {
			if _, n := m.Offer(s, id); n != 0 {
				t.Fatal(path, id, n)
			}
		}
	}
	if _, err := m.Explore(st.Options{Schedule: "0,0,0,1,1,1"}); err != nil {
		t.Fatal(err)
	}
}

func TestCycleReplay(t *testing.T) {
	f := snapshot_Cycle_machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := st.ManagedFixture(cfg, Cycle)
		if err != nil {
			t.Fatal(err)
		}
		a, b := blocked(t, m, st.Options{}), blocked(t, f, st.Options{})
		if got := blocked(t, f, st.Options{Schedule: st.Schedule(a)}); !slices.Equal(a, got) {
			t.Fatal(a, got)
		}
		if got := blocked(t, m, st.Options{Schedule: st.Schedule(b)}); !slices.Equal(b, got) {
			t.Fatal(b, got)
		}
	}
}
