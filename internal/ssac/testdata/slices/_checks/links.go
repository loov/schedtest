package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 280 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 94 || got.Steps != 148 || got.Runs != 61) {
			t.Fatal(got)
		}
	}
	// Give each allocation the identity of its writer. This calculation
	// never moves values and does not depend on the collector's ordering.
	type state struct {
		pc, choice, saved [2]int
		values            [3]int
		links             [2]int
		sum               int
	}
	paths := 0
	var walk func(worldSSA, state)
	walk = func(s worldSSA, w state) {
		if s.W1 != w.sum || m.Check(s) != nil {
			t.Fatal(s, w)
		}
		for i, owner := range w.links {
			p := s.W0[i]
			if owner == 0 {
				if p != (addrSSA{}) {
					t.Fatal(s, w)
				}
			} else if p.base != 3 || s.W2[p.off] != w.values[owner] {
				t.Fatal(s, w)
			}
		}
		if w.pc == [2]int{4, 4} {
			paths++
			return
		}
		for i, pc := range w.pc {
			if pc == 4 {
				continue
			}
			label, n := m.Offer(s, i)
			if n != 1 && pc != 1 || pc == 1 && n != 2 {
				t.Fatal(s, i, n)
			}
			for v := range n {
				x := w
				x.pc[i]++
				switch pc {
				case 1:
					x.values[i+1] = v + 1
					x.choice[i] = v
					x.links[v] = i + 1
				case 2:
					x.saved[i] = w.links[w.choice[i]]
				case 3:
					x.values[w.saved[i]] += 3
					x.sum += x.values[w.links[w.choice[i]]]
				}
				c := st.Choice{Actor: i, Label: label, Variant: v}
				next := m.Resume(s, c)
				walk(next, x)
				if next != m.Resume(s, c) {
					t.Fatal("unstable replay", c, s)
				}
			}
		}
	}
	walk(m.Initial, state{})
	if paths != 280 {
		t.Fatal(paths)
	}
}
