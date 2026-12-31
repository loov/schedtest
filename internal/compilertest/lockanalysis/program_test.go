package lockanalysis

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*schedtest.Scenario)
		steps int
	}{
		{"Plain", Plain, 3},
		{"Writer", Writer, 5},
		{"Reader", Reader, 3},
		{"NoProbe", NoProbe, 2},
		{"Ignored", Ignored, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
				if err != nil || !got.Complete || got.Steps != tc.steps {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}
