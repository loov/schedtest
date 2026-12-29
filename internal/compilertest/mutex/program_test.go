package mutex

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

// The fixed overlay models ordinary scheduling. Exercise the same
// scenarios with the model's additional memory scheduling points.
func TestMutexShared(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setup    func(*st.Scenario)
		deadlock bool
	}{
		{"Split", Split, false},
		{"DeferredAcquire", DeferredAcquire, false},
		{"Counter", Counter, false},
		{"MethodCounter", MethodCounter, false},
		{"LoopCounter", LoopCounter, false},
		{"Reset", Reset, false},
		{"ReadBeforeLock", ReadBeforeLock, false},
		{"Deferred", Deferred, false},
		{"Slots", Slots, false},
		{"Cycle", Cycle, true},
		{"Signals", Signals, false},
		{"Broadcast", Broadcast, false},
		{"Recheck", Recheck, false},
		{"Distinct", Distinct, false},
		{"FieldWait", FieldWait, false},
		{"FieldNoise", FieldNoise, false},
		{"Drain", Drain, false},
		{"FreshLoop", FreshLoop, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (st.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				got, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
				if tc.deadlock {
					var f *st.Failure
					if !errors.As(err, &f) || f.Cause != st.Deadlock(0) {
						t.Fatal(r, err)
					}
				} else if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}
