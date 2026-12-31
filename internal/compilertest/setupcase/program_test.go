package setupcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestSetupShared(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"Bindings": Bindings, "Branches": Branches, "Views": Views,
		"DistinctViews": DistinctViews, "DistinctRecords": DistinctRecords,
		"Rotate": Rotate, "Width": Width, "Nested": Nested, "Channels": Channels,
	} {
		t.Run(name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(setup)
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
