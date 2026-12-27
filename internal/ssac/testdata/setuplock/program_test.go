package setuplock

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*st.Scenario)
	}{
		{"Publish", Publish},
		{"Branch", Branch},
		{"Fresh", Fresh},
		{"Overlap", Overlap},
		{"Store", Store},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (st.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				got, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
				if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		})
	}
}
