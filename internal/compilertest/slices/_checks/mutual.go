package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Mutual, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 20 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 15 || got.Steps != 24 || got.Runs != 10) {
			t.Fatal(got)
		}
	}
	// Either writer can allocate first. Whichever finishes first
	// must leave exactly one other pair of nodes at offset zero.
	var walk func(worldSSA)
	walk = func(s worldSSA) {
		live := 0
		for i, f := range s.Actors {
			if f.PC != 1 {
				continue
			}
			p := s.Roots[i].r0
			if int(p.off) != live || p.base != 0 || s.W0[live].F0 != (addrSSA{base: 3, off: p.off}) || s.W2[live].F0 != 7 || s.W2[live].F1 != (addrSSA{base: 1, off: p.off}) {
				t.Fatal(s)
			}
			live++
		}
		if s.W1 != live || s.W3 != live {
			t.Fatal(s)
		}
		for j := live; j < 2; j++ {
			if s.W0[j] != (node0SSA{}) || s.W2[j] != (node1SSA{}) {
				t.Fatal(s)
			}
		}
		for i := range s.Actors {
			if label, n := m.Offer(s, i); n != 0 {
				walk(m.Resume(s, st.Choice{Actor: i, Label: label}))
			}
		}
	}
	walk(m.Initial)
}
