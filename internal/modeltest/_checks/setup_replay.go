package modeltest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func invariantSSA[S comparable](t *testing.T, m st.Machine[S], opts st.Options) (st.Violation, []st.Choice) {
	t.Helper()
	_, err := m.Explore(opts)
	var failure *st.Failure
	var v st.Violation
	if !errors.As(err, &failure) || !errors.As(failure.Cause, &v) || len(failure.Path) != 2 {
		t.Fatal(opts, err)
	}
	return v, failure.Path
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		invariantSSA(t, m, opts)
	}
	// Both closures run the same code and have the same entry label.
	// Only the selected iteration's x changes alongside the shared clock.
	if m.Initial.Shared.T0[0] != 0 || m.Initial.Shared.T0[1] != 0 || m.Initial.Shared.T0[2] != 1 {
		t.Fatal(m.Initial)
	}
	for first := range 2 {
		s := m.Resume(m.Initial, st.Choice{Actor: first, Label: "flip"})
		if s.Shared.T0[0] != 1 || s.Shared.T0[1] != 1-first || s.Shared.T0[2] != 1-first || m.Check(s) != nil {
			t.Fatal(first, s)
		}
		s = m.Resume(s, st.Choice{Actor: 1 - first, Label: "flip"})
		if s.Shared.T0[0] != 2 || s.Shared.T0[1] != 1 || s.Shared.T0[2] != 0 || m.Check(s) == nil {
			t.Fatal(first, s)
		}
	}
}

func checkCompare(t *testing.T) {
	fixed := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		model, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range []string{"0,1", "1,0"} {
			v, path := invariantSSA(t, model, st.Options{Schedule: schedule})
			w, replay := invariantSSA(t, fixed, st.Options{Schedule: st.Schedule(path)})
			if v != w || !slices.Equal(path, replay) {
				t.Fatal(v, w, path, replay)
			}
			u, again := invariantSSA(t, model, st.Options{Schedule: st.Schedule(replay)})
			if u != w || !slices.Equal(again, replay) {
				t.Fatal(u, w, again, replay)
			}
		}
	}
}
