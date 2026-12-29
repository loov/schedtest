package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{Verify: true}, {Compact: true, Audit: true}, {Exhaustive: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || opts.Exhaustive && got.Runs != 6 {
			t.Fatal(got, err)
		}
	}
	s := m.Initial
	for _, id := range []int{0, 1, 1, 0} {
		label, _ := m.Offer(s, id)
		s = m.Resume(s, st.Choice{Label: label, Actor: id})
	}
	if s.W1 != 8 || s.W2.limit != 2 || s.W3[s.W2.addr.off] != 2 {
		t.Fatal(s)
	}
}
