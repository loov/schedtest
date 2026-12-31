package helperflow

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestShared(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){"Loop": Loop, "Repeated": Repeated, "Lanes": Lanes} {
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

func TestCaseWidth(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, n := range []int{0, 3} {
			m, err := schedtest.CompileCase(n, Width)
			if err != nil {
				t.Fatal(err)
			}
			got, err := m.Explore(schedtest.Options{Exhaustive: true})
			if err != nil || !got.Complete || got.Runs != max(n, 1) {
				t.Fatal(n, got, err)
			}
		}
	})
}
