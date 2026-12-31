package laneobserver

import (
	"maps"
	"testing"

	"github.com/loov/schedtest"
)

// Verify enumerates nearly seven billion paths for SumThree under
// SharedMemory. Count paths through the acyclic graph once per state
// and compare the same reached and terminal sets for each reduction.
func TestSharedGraph(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(*schedtest.Scenario)
		states int
		paths  uint64
	}{
		{"SumThree", SumThree, 1349, 6966141000},
		{"RangeSum", RangeSum, 1024, 1010809800},
		{"CountZero", CountZero, 189, 525525},
		{"RepeatedRange", RepeatedRange, 279, 3280410},
		{"OrderedRead", OrderedRead, 1261, 2804092200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			reached, terminal := map[schedtest.ModelState]bool{}, map[schedtest.ModelState]bool{}
			memo := map[schedtest.ModelState]uint64{}
			var count func(schedtest.ModelState) uint64
			count = func(s schedtest.ModelState) uint64 {
				if paths, seen := memo[s]; seen {
					if paths == 0 {
						t.Fatal("cycle")
					}
					return paths
				}
				memo[s] = 0
				var paths uint64
				for actor := range m.Actors {
					label, n := m.Offer(s, actor)
					for i := range n {
						next := m.Resume(s, schedtest.Choice{Actor: actor, Label: label, Variant: i})
						if err := m.Check(next); err != nil {
							t.Fatal(err)
						}
						reached[next] = true
						paths += count(next)
					}
				}
				if paths == 0 {
					terminal[s] = true
					if err := m.Terminal(s); err != nil {
						t.Fatal(err)
					}
					paths = 1
				}
				memo[s] = paths
				return paths
			}
			if paths := count(m.Initial); paths != tc.paths || len(reached) != tc.states || len(terminal) != 1 {
				t.Fatal(paths, len(reached), len(terminal))
			}
			for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
				p := m
				ends, seen := map[schedtest.ModelState]bool{}, map[schedtest.ModelState]bool{}
				p.Terminal = func(s schedtest.ModelState) error { ends[s] = true; return m.Terminal(s) }
				all := r != schedtest.ReductionEntry && r != schedtest.ReductionDPOR
				if all {
					p.Check = func(s schedtest.ModelState) error { seen[s] = true; return m.Check(s) }
				}
				got, err := p.Explore(schedtest.Options{Reduction: r})
				if err != nil || !got.Complete || !maps.Equal(ends, terminal) || all && !maps.Equal(seen, reached) {
					t.Fatal(r, got, err, len(ends), len(seen))
				}
			}
		})
	}
}
