package structcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

// The shared-memory model adds access steps. Check that it still
// reaches the last defer and reports the same cause under reduction.
func TestFaultSharedMemory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*st.Scenario)
		last  string
	}{
		{"Bounds", DeferredBounds, "finish"},
		{"Divide", DeferredDivide, "last"},
		{"Callback", CallbackPanic, "held"},
		{"Recovered", RecoveredResult, ""},
		{"RecoverBool", RecoverBool, ""},
		{"RecoveryWrites", RecoveryWrites, ""},
		{"NestedRecovery", NestedRecovery, ""},
		{"PayloadTypes", PayloadTypes, ""},
		{"PayloadRuntime", PayloadRuntime, ""},
		{"PayloadReplacement", PayloadReplacement, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (st.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				got, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
				if tc.last == "" {
					if err != nil || !got.Complete {
						t.Fatal(r, got, err)
					}
					continue
				}
				f, ok := errors.AsType[*st.Failure](err)
				if !ok || !slices.ContainsFunc(f.Path, func(c st.Choice) bool { return c.Label == tc.last }) {
					t.Fatal(r, got, err)
				}
				_, err = m.Explore(st.Options{Schedule: st.Schedule(f.Path)})
				replay, ok := errors.AsType[*st.Failure](err)
				if !ok || replay.Cause != f.Cause {
					t.Fatal(r, f, err)
				}
			}
		})
	}
}
