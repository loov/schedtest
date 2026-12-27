package lockanalysis

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*st.Scenario)
		steps int
	}{
		{"Plain", Plain, 3},
		{"Writer", Writer, 5},
		{"Reader", Reader, 3},
		{"NoProbe", NoProbe, 2},
		{"Ignored", Ignored, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (st.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				got, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
				if err != nil || !got.Complete || got.Steps != tc.steps {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}
