package selectcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func failureSSA[S comparable](t *testing.T, m st.Machine[S], opts st.Options) []st.Choice {
	t.Helper()
	_, err := m.Explore(opts)
	var failure *st.Failure
	var violation st.Violation
	if !errors.As(err, &failure) || !errors.As(failure.Cause, &violation) {
		t.Fatal(opts, err)
	}
	return failure.Path
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	// Recording only a channel transfer would omit the shared write
	// and the invariant read that explain this failure.
	if m.History != nil {
		t.Fatal("partial history for a select with shared state")
	}
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		path := failureSSA(t, m, opts)
		s := m.Initial
		for _, c := range path {
			s = m.Resume(s, c)
		}
		if s.W1 != 5 || s.W2 != 1 {
			t.Fatal(path, s)
		}
	}
	// Choosing case zero or parking the receiver first must pass.
	for _, schedule := range []string{"0,1,0,1", "1,0,1.1,0"} {
		if _, err := m.Explore(st.Options{Schedule: schedule}); err != nil {
			t.Fatal(err)
		}
	}
}

func checkCompare(t *testing.T) {
	f := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := cfg.Compile(Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []st.Options{{}, {Schedule: "0,1,0.1,1"}, {Schedule: "0,1,1.1"}} {
			model := failureSSA(t, m, opts)
			fixed := failureSSA(t, f, opts)
			if replay := failureSSA(t, f, st.Options{Schedule: st.Schedule(model)}); !slices.Equal(model, replay) {
				t.Fatal(model, replay)
			}
			if replay := failureSSA(t, m, st.Options{Schedule: st.Schedule(fixed)}); !slices.Equal(fixed, replay) {
				t.Fatal(fixed, replay)
			}
		}
	}
}
