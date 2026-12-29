package caseinput

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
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

func checkCompiled(t *testing.T) {
	for _, x := range casesSSA() {
		initial := x
		maxGot, runs := expectedSSA(x)
		m, err := machineSSA(&x)
		if err != nil {
			t.Fatal(x, err)
		}
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
			stats, err := m.Explore(opts)
			if maxGot > x.Limit {
				if _, ok := errors.AsType[st.Violation](err); !ok {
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
}

func checkCompare(t *testing.T) {
	for _, x := range casesSSA() {
		f, err := machineSSA(&x)
		if err != nil {
			t.Fatal(x, err)
		}
		for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
			m, err := st.CompileCaseWithConfig(cfg, &x, setupSSA)
			if err != nil {
				t.Fatal(x, err)
			}
			if f.Actors != m.Actors {
				t.Fatal(x, f.Actors, m.Actors)
			}
			forward := map[st.ModelState]worldSSA{}
			reverse := map[worldSSA]st.ModelState{}
			var walk func(st.ModelState, worldSSA, []st.Choice)
			walk = func(a st.ModelState, b worldSSA, path []st.Choice) {
				if old, ok := forward[a]; ok && old != b {
					t.Fatal(x, path, "lost merge", old, b)
				}
				// ModelCompare assigns a fresh ID to every prefix.
				if old, ok := reverse[b]; cfg.Mode != st.ModelCompare && ok && old != a {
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
						want = st.EntryLabel(m, a, i)
					}
					if n != k || n > 0 && want != name {
						t.Fatal(x, path, i, want, n, name, k)
					}
					for j := range n {
						c := st.Choice{Actor: i, Label: label, Variant: j}
						after := m.Resume(a, c)
						c.Label = name
						walk(after, f.Resume(b, c), append(path, c))
					}
				}
			}
			walk(m.Initial, f.Initial, nil)
		}
	}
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
