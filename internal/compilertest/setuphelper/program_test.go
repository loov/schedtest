package setuphelper

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"Distinct": Distinct, "Shared": Shared, "Receivers": Receivers, "Modes": Modes,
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
