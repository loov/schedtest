package rwmutex

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for _, tc := range []struct {
		name     string
		setup    func(*st.Scenario)
		deadlock bool
	}{
		{"Setup", Setup, false},
		{"Readers", Readers, false},
		{"Mixed", Mixed, false},
		{"Nested", Nested, false},
		{"Recursive", Recursive, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (st.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				got, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
				if tc.deadlock {
					f, ok := errors.AsType[*st.Failure](err)
					if !ok || f.Cause != st.Deadlock(0) {
						t.Fatal(r, err)
					}
				} else if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}
