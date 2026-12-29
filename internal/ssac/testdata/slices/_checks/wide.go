package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	checkNativeTraces(t, Wide, m)
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if opts.Exhaustive && got.Runs != 6 {
			t.Fatal(got)
		}
		if !opts.Exhaustive && !opts.Verify && (got.States != 8 || got.Steps != 12 || got.Runs != 5) {
			t.Fatal(got)
		}
	}
	s := m.Initial
	for _, id := range []int{1, 0, 1, 0} {
		label, _ := m.Offer(s, id)
		s = m.Resume(s, st.Choice{Actor: id, Label: label})
	}
	if s.W1 != 9 || s.W0[0] != (addrSSA{}) {
		t.Fatal(s)
	}
}
