package lanes

import (
	"testing"

	"github.com/loov/schedtest"
)

// Use one column without a choice for the exhaustive shared-memory
// reference. The compiled tests exercise both columns at a pause.
func sharedAlias(s *schedtest.Scenario, change func(worker, []int) int) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			if change(i, slots) != 1 {
				panic("wrong slot")
			}
		})
	}
	s.Lanes(0, slots)
}

func TestSharedAliases(t *testing.T) {
	t.Run("IndirectIndex", func(t *testing.T) { checkShared(t, func(s *schedtest.Scenario) { sharedAlias(s, indirectIndex) }) })
	t.Run("CopiedSlot", func(t *testing.T) { checkShared(t, func(s *schedtest.Scenario) { sharedAlias(s, copiedSlot) }) })
}

func TestCaseAliases(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, setup := range []func(*schedtest.Scenario){IndirectIndex, CopiedSlot} {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				got, err := m.Explore(schedtest.Options{Reduction: r, Verify: true})
				if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		}
	})
}
