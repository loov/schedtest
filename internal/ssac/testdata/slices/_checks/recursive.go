package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Recursive, m)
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
		// Check the identity of every live allocation, even if a
		// suspended writer is the sole remaining owner.
		var seen [3]bool
		var offsets [3]wordSSA
		live := 0
		check := func(owner int, p addrSSA) {
			if owner == 0 {
				if p != (addrSSA{}) {
					t.Fatal(s, w)
				}
				return
			}
			if p.base != 3 || int(p.off) >= s.W3 {
				t.Fatal(s, w)
			}
			v := s.W2[p.off]
			if v.F0 != w.values[owner] || v.F1 != p || v.F2 != (addrSSA{}) {
				t.Fatal(s, w)
			}
			if seen[owner] && offsets[owner] != p.off {
				t.Fatal(s, w)
			}
			if !seen[owner] {
				live++
				seen[owner] = true
				offsets[owner] = p.off
			}
		}
		for i, owner := range w.links {
			check(owner, s.W0[i])
			if w.pc[i] == 3 {
				check(w.saved[i], packSSA(s.Roots[i].r8))
			}
		}
		if live != s.W3 || live == 2 && offsets[1] == offsets[2] {
			t.Fatal(s, w)
		}
		for i := live; i < 2; i++ {
			if s.W2[i] != (node0SSA{}) {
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
