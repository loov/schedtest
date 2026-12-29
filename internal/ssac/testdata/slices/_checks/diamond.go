package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Diamond, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 1 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 4 || got.Steps != 4 || got.Runs != 1) {
			t.Fatal(got)
		}
	}
	s := m.Initial
	for step := range 4 {
		label, _ := m.Offer(s, 0)
		s = m.Resume(s, st.Choice{Label: label})
		if step < 2 {
			left, right, child := s.W3[0], s.W5[0], s.W7[0]
			if s.W4 != 1 || s.W6 != 1 || s.W8 != 1 || left.F1.base != 6 || right.F1.base != 4 || left.F2.base != 8 || left.F2 != right.F2 || child.F0 != 7 {
				t.Fatal(step, s)
			}
			if step == 0 && (s.W2.addr.base != 9 || s.W9[0].base != 4) || step == 1 && s.W9[0] != (addrSSA{}) {
				t.Fatal(step, s)
			}
		} else if s.W1 != 11 || s.W4 != 0 || s.W6 != 0 || s.W8 != 0 || s.W3[0] != (node0SSA{}) || s.W5[0] != (node0SSA{}) || s.W7[0] != (node0SSA{}) {
			t.Fatal(step, s)
		}
	}
}
