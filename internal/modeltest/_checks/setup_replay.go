package modeltest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

func invariantSSA[S comparable](t *testing.T, m schedtest.Machine[S], opts schedtest.Options) (schedtest.Violation, []schedtest.Choice) {
	t.Helper()
	_, err := m.Explore(opts)
	var failure *schedtest.Failure
	var v schedtest.Violation
	if !errors.As(err, &failure) || !errors.As(failure.Cause, &v) || len(failure.Path) != 2 {
		t.Fatal(opts, err)
	}
	return v, failure.Path
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		invariantSSA(t, m, opts)
	}
	// Both closures run the same code and have the same entry label.
	// Only the selected iteration's x changes alongside the shared clock.
	if m.Initial.Shared.T0[0] != 0 || m.Initial.Shared.T0[1] != 0 || m.Initial.Shared.T0[2] != 1 {
		t.Fatal(m.Initial)
	}
	for first := range 2 {
		s := m.Resume(m.Initial, schedtest.Choice{Actor: first, Label: "flip"})
		if s.Shared.T0[0] != 1 || s.Shared.T0[1] != 1-first || s.Shared.T0[2] != 1-first || m.Check(s) != nil {
			t.Fatal(first, s)
		}
		s = m.Resume(s, schedtest.Choice{Actor: 1 - first, Label: "flip"})
		if s.Shared.T0[0] != 2 || s.Shared.T0[1] != 1 || s.Shared.T0[2] != 0 || m.Check(s) == nil {
			t.Fatal(first, s)
		}
	}
}

func checkCompare(t *testing.T) {
	fixed := machineSSA()
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		model, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range []string{"0,1", "1,0"} {
			v, path := invariantSSA(t, model, schedtest.Options{Schedule: schedule})
			w, replay := invariantSSA(t, fixed, schedtest.Options{Schedule: schedtest.Schedule(path)})
			if v != w || !slices.Equal(path, replay) {
				t.Fatal(v, w, path, replay)
			}
			u, again := invariantSSA(t, model, schedtest.Options{Schedule: schedtest.Schedule(replay)})
			if u != w || !slices.Equal(again, replay) {
				t.Fatal(u, w, again, replay)
			}
		}
	}
}
