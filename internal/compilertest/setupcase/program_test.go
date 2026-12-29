package setupcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestSetupShared(t *testing.T) {
	for name, setup := range map[string]func(*st.Scenario){
		"Bindings": Bindings, "Branches": Branches, "Views": Views,
		"DistinctViews": DistinctViews, "DistinctRecords": DistinctRecords,
		"Rotate": Rotate, "Width": Width, "Nested": Nested, "Channels": Channels,
	} {
		t.Run(name, func(t *testing.T) {
			m, err := (st.ModelConfig{SharedMemory: true}).Compile(setup)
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
