package setuplock

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*schedtest.Scenario)
	}{
		{"Publish", Publish},
		{"Branch", Branch},
		{"Fresh", Fresh},
		{"Overlap", Overlap},
		{"Store", Store},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
				if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}
