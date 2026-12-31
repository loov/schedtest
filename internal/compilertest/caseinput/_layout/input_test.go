package caseinput

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func inputs() []input {
	var cases []input
	for n := 1; n <= 4; n++ {
		for next := 1; next <= 4; next++ {
			for limit := 0; limit <= 3; limit++ {
				cases = append(cases, input{Count: n, Next: next, Limit: limit})
			}
		}
	}
	return cases
}

func expectedPick(x input) (maxGot, runs int) {
	return max(x.Count, x.Next) - 1, 2*x.Count + x.Next
}

func expectedConditional(x input) (maxGot, runs int) {
	switch {
	case x.Next == 3 && x.Count < 3:
		return x.Count + 2, 90
	case x.Next == 2 && x.Count == 1:
		return 2, 6
	case x.Count%2 == 0:
		return 3, 6
	default:
		return 1, 1
	}
}

func grids() []grid {
	var cases []grid
	for n := 1; n <= 3; n++ {
		for limit := 2; limit <= 7; limit++ {
			cases = append(cases, grid{Cells: [2][3]int{{1, n, 2}, {2, 3, 1}}, Limit: limit})
		}
	}
	return cases
}

func expectedGrid(x grid) (maxGot, runs int) {
	return x.Cells[0][1] + x.Cells[1][1] + 1, 12
}

func expectedDynamicRow(x grid) (maxGot, runs int) {
	return x.Cells[1][1] + 4, 30
}

func TestPickInputs(t *testing.T) {
	checkInputs(t, inputs(), Pick, snapshot_Pick_machineSSA, expectedPick)
}

func TestConditionalInputs(t *testing.T) {
	checkInputs(t, inputs(), Conditional, snapshot_Conditional_machineSSA, expectedConditional)
}

func TestGridInputs(t *testing.T) {
	checkInputs(t, grids(), Grid, snapshot_Grid_machineSSA, expectedGrid)
}

func TestDynamicRowInputs(t *testing.T) {
	checkInputs(t, grids(), DynamicRow, snapshot_DynamicRow_machineSSA, expectedDynamicRow)
}

func TestPipeInputs(t *testing.T) {
	checkInputs(t, pipes(), Pipe, snapshot_Pipe_machineSSA, expectedPipe)
}

func TestDrainInputs(t *testing.T) {
	checkInputs(t, pipes(), Drain, snapshot_Drain_machineSSA, expectedDrain)
}

func (x input) limit() int { return x.Limit }
func (g grid) limit() int  { return g.Limit }

func checkInputs[C interface {
	comparable
	limit() int
}, S comparable](t *testing.T, cases []C, setup func(*schedtest.Scenario, *C), fixed func(*C) (schedtest.Machine[S], error), expected func(C) (int, int)) {
	t.Run("compiled", func(t *testing.T) {
		for _, x := range cases {
			initial := x
			maxGot, runs := expected(x)
			m, err := fixed(&x)
			if err != nil {
				t.Fatal(x, err)
			}
			for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
				stats, err := m.Explore(opts)
				if maxGot > x.limit() {
					if _, ok := errors.AsType[schedtest.Violation](err); !ok {
						t.Fatal(x, opts, err)
					}
				} else if err != nil || !stats.Complete || opts.Exhaustive && stats.Runs != runs {
					t.Fatal(x, opts, stats, err)
				}
			}
			if x != initial {
				t.Fatal("case input changed", initial, x)
			}
		}
	})
	t.Run("compare", func(t *testing.T) {
		for _, x := range cases {
			f, err := fixed(&x)
			if err != nil {
				t.Fatal(x, err)
			}
			for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
				m, err := schedtest.ManagedCaseFixture(cfg, &x, setup)
				if err != nil {
					t.Fatal(x, err)
				}
				if f.Actors != m.Actors {
					t.Fatal(x, f.Actors, m.Actors)
				}
				forward := map[schedtest.ModelState]S{}
				reverse := map[S]schedtest.ModelState{}
				var walk func(schedtest.ModelState, S, []schedtest.Choice)
				walk = func(a schedtest.ModelState, b S, path []schedtest.Choice) {
					if old, ok := forward[a]; ok && old != b {
						t.Fatal(x, path, "lost merge", old, b)
					}
					// ModelCompare assigns a fresh ID to every prefix.
					if old, ok := reverse[b]; cfg.Mode != schedtest.ModelCompare && ok && old != a {
						t.Fatal(x, cfg, path, "extra merge", old, a)
					}
					forward[a], reverse[b] = b, a
					// Scenario invariants run after each transition.
					if len(path) != 0 {
						want, got := m.Check(a), f.Check(b)
						if want != got {
							t.Fatal(x, cfg, path, want, got)
						}
						if want != nil {
							return
						}
					}
					for i := range m.Actors {
						label, n := m.Offer(a, i)
						name, k := f.Offer(b, i)
						want := label
						if m.Unstarted(a, i) {
							want = schedtest.EntryLabel(m, a, i)
						}
						if n != k || n > 0 && want != name {
							t.Fatal(x, path, i, want, n, name, k)
						}
						for j := range n {
							c := schedtest.Choice{Actor: i, Label: label, Variant: j}
							after := m.Resume(a, c)
							c.Label = name
							walk(after, f.Resume(b, c), append(path, c))
						}
					}
				}
				walk(m.Initial, f.Initial, nil)
			}
		}
	})
}

func pipes() []input {
	var cases []input
	for _, n := range []int{0, 1, 2, 64} {
		for _, bound := range []int{11 + n, 12 + n} {
			cases = append(cases, input{Count: n, Limit: bound})
		}
	}
	return cases
}

func expectedPipe(x input) (maxGot, runs int) {
	switch x.Count {
	case 0:
		return 12, 8
	case 1:
		return 13, 18
	default:
		return 12 + x.Count, 16
	}
}

func expectedDrain(x input) (maxGot, runs int) {
	if x.Count == 0 {
		return 12, 6
	}
	return 12 + x.Count, 11
}

func TestPlaneInput(t *testing.T) {
	m, err := snapshot_UnknownPlane_machineSSA([2][3][4]int{})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Explore(schedtest.Options{Exhaustive: true}); err != nil || !got.Complete || got.Runs != 2 {
		t.Fatal(got, err)
	}
}

func TestTimeInput(t *testing.T) {
	m, err := snapshot_timeUse_machineSSA(new(syncInput))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.Explore(schedtest.Options{}); err != nil || !got.Complete || got.Runs != 1 {
		t.Fatal(got, err)
	}
}
