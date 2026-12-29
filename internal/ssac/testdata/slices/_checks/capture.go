package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 74 || got.Steps != 120 || got.Runs != 53 {
			t.Fatal(got, err)
		}
	}
	for _, reduce := range []st.Reduction{st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
		if got, err := m.Explore(st.Options{Reduction: reduce, Verify: true}); err != nil || !got.Complete {
			t.Fatal(reduce, got, err)
		}
	}
	for _, spare := range []int{0, 1, 0} {
		s := m.Initial
		for i := range 2 {
			for step := range 4 {
				label, n := m.Offer(s, i)
				c := st.Choice{Actor: i, Label: label}
				if n == 2 {
					c.Variant = spare
				}
				a := m.Access(s, i)
				if a.Read&2 == 0 || a.Write != []uint64{0, 0, 3, 1}[step] {
					t.Fatal(i, step, a)
				}
				s = m.Resume(s, c)
			}
		}
		if s.W0 != [4]int{3, 3, 2 * spare, 0} || s.W1[spare] != 2 {
			t.Fatal(spare, s)
		}
	}
}
