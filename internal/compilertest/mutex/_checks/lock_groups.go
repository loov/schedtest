package mutex

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	if (m.Canonical != nil) != (groupsSSA > 0) || (m.Representative != nil) != (groupsSSA > 0) {
		t.Fatal("unexpected symmetry proof")
	}
	if groupsSSA == 0 {
		return
	}
	for _, opts := range []st.Options{
		{Symmetry: true, Verify: true}, {Compact: true, Symmetry: true, Verify: true},
		{Reduction: st.ReductionPartialOrder, Verify: true},
		{Reduction: st.ReductionDynamicOrder, Verify: true},
		{Reduction: st.ReductionDPOR, Verify: true},
		{Reduction: st.ReductionEntry, Verify: true},
	} {
		if got, err := m.Explore(opts); err != nil || !got.Complete {
			t.Fatal(opts, got, err)
		}
	}
	// Keep every successor and use the identity key. Only the independent
	// swap proof can detect a duplicate initial choice for one member.
	for i := range groupsSSA {
		bad := m
		bad.Canonical = func(s worldSSA) worldSSA { return s }
		bad.Representative = nil
		bad.Offer = func(s worldSSA, a int) (string, int) {
			label, n := m.Offer(s, a)
			if a == 2*i+1 && m.Unstarted(s, a) {
				n++
			}
			return label, n
		}
		if _, err := bad.Explore(st.Options{Symmetry: true, Verify: true}); st.RejectedSwap(err) != 2*i {
			t.Fatal(i, err)
		}
	}
}
