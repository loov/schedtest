package rwmutex

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setup    func(*schedtest.Scenario)
		deadlock bool
	}{
		{"Setup", Setup, false},
		{"Readers", Readers, false},
		{"Mixed", Mixed, false},
		{"Nested", Nested, false},
		{"Recursive", Recursive, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
				if tc.deadlock {
					f, ok := errors.AsType[*schedtest.Failure](err)
					if !ok || f.Cause != schedtest.Deadlock(0) {
						t.Fatal(r, err)
					}
				} else if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}
