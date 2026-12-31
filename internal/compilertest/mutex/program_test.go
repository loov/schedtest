package mutex

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

// The fixed overlay models ordinary scheduling. Exercise the same
// scenarios with the model's additional memory scheduling points.
func TestMutexShared(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setup    func(*schedtest.Scenario)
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
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
				if tc.deadlock {
					var f *schedtest.Failure
					if !errors.As(err, &f) || f.Cause != schedtest.Deadlock(0) {
						t.Fatal(r, err)
					}
				} else if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}
