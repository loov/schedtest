package caseinput

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest"
)

func TestGridShared(t *testing.T) {
	// Copying column 1 after the other actor's increment yields 6.
	t.Run("Grid", func(t *testing.T) { testGridShared(t, Grid, 6) })
	// Choosing cell [1][1] adds 3 to the other actor's increment.
	t.Run("DynamicRow", func(t *testing.T) { testGridShared(t, DynamicRow, 7) })
}

func testGridShared(t *testing.T, setup func(*schedtest.Scenario, *grid), maxGot int) {
	for _, limit := range []int{maxGot - 1, maxGot} {
		x := grid{Cells: [2][3]int{{1, 2, 2}, {2, 3, 1}}, Limit: limit}
		m, err := (schedtest.ModelConfig{SharedMemory: true}).CompileCase(&x, setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			stats, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
			if limit < maxGot {
				if _, ok := errors.AsType[schedtest.Violation](err); !ok {
					t.Fatal(limit, r, err)
				}
			} else if err != nil || !stats.Complete {
				t.Fatal(limit, r, stats, err)
			}
		}
	}
}

func TestRowBounds(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, tc := range []struct {
			setup func(*schedtest.Scenario, [2][3]int)
			index int
			bad   bool
		}{{OffsetGroup, 0, true}, {TooManyChoices, 0, true}, {UnknownRow, -1, true}, {UnknownRow, 1, false}, {UnknownRow, 2, true}} {
			m, err := schedtest.CompileCase([2][3]int{{tc.index}}, tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
				got, err := m.Explore(opts)
				if tc.bad {
					if err == nil || !strings.Contains(err.Error(), "array.go:") || !strings.Contains(err.Error(), "index out of range") {
						t.Fatal(tc, got, err)
					}
				} else if err != nil || !got.Complete {
					t.Fatal(tc, got, err)
				}
			}
		}
	})
}
