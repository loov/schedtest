package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Drop, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 1 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 3 || got.Steps != 3 || got.Runs != 1) {
			t.Fatal(got)
		}
	}
	s := m.Initial
	if s.W0 != (addrSSA{}) {
		t.Fatal(s)
	}
	for step := range 3 {
		label, _ := m.Offer(s, 0)
		s = m.Resume(s, st.Choice{Label: label})
		if step == 0 {
			if s.W0.base != 3 || s.W3 != 1 || s.W2[0].F1 != s.W0 {
				t.Fatal(s)
			}
		} else if s.W0 != (addrSSA{}) || s.W3 != 0 || s.W2[0] != (node0SSA{}) || s.W1[0] != (step == 2) {
			t.Fatal(step, s)
		}
	}
}
