package lanes

import (
	"testing"

	st "github.com/loov/schedtest"
)

// Use one column without a choice for the exhaustive shared-memory
// reference. The compiled tests exercise both columns at a pause.
func sharedAlias(s *st.Scenario, change update) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			if change(i, slots) != 1 {
				panic("wrong slot")
			}
		})
	}
	st.Lanes(s, 0, slots)
}

func TestSharedAliases(t *testing.T) {
	t.Run("IndirectIndex", func(t *testing.T) { checkShared(t, func(s *st.Scenario) { sharedAlias(s, indirectIndex) }) })
	t.Run("CopiedSlot", func(t *testing.T) { checkShared(t, func(s *st.Scenario) { sharedAlias(s, copiedSlot) }) })
}

func TestCaseAliases(t *testing.T) {
	st.RunTest(t, func(t *testing.T) {
		for _, setup := range []func(*st.Scenario){IndirectIndex, CopiedSlot} {
			m, err := st.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range []st.Reduction{st.ReductionNone, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
				got, err := m.Explore(st.Options{Reduction: r, Verify: true})
				if err != nil || !got.Complete {
					t.Fatal(r, got, err)
				}
			}
		}
	})
}
