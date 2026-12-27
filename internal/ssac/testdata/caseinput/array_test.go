package caseinput

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func TestGridShared(t *testing.T) {
	// Copying column 1 after the other actor's increment yields 6.
	t.Run("Grid", func(t *testing.T) { testGridShared(t, Grid, 6) })
	// Choosing cell [1][1] adds 3 to the other actor's increment.
	t.Run("DynamicRow", func(t *testing.T) { testGridShared(t, DynamicRow, 7) })
}

func testGridShared(t *testing.T, setup func(*st.Scenario, *grid), maxGot int) {
	for _, limit := range []int{maxGot - 1, maxGot} {
		x := grid{Cells: [2][3]int{{1, 2, 2}, {2, 3, 1}}, Limit: limit}
		m, err := st.CompileCaseWithConfig(st.ModelConfig{SharedMemory: true}, &x, setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
			stats, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
			if limit < maxGot {
				if _, ok := errors.AsType[st.Violation](err); !ok {
					t.Fatal(limit, r, err)
				}
			} else if err != nil || !stats.Complete {
				t.Fatal(limit, r, stats, err)
			}
		}
	}
}
