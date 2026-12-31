package structcase

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

// The shared-memory model adds access steps. Check that it still
// reaches the last defer and reports the same cause under reduction.
func TestFaultSharedMemory(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*schedtest.Scenario)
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
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
				if tc.last == "" {
					if err != nil || !got.Complete {
						t.Fatal(r, got, err)
					}
					continue
				}
				f, ok := errors.AsType[*schedtest.Failure](err)
				if !ok || !slices.ContainsFunc(f.Path, func(c schedtest.Choice) bool { return c.Label == tc.last }) {
					t.Fatal(r, got, err)
				}
				_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(f.Path)})
				replay, ok := errors.AsType[*schedtest.Failure](err)
				if !ok || replay.Cause != f.Cause {
					t.Fatal(r, f, err)
				}
			}
		})
	}
}
