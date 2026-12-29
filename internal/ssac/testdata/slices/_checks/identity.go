package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{Verify: true}, {Compact: true, Audit: true}} {
		got, err := m.Explore(opts)
		if err != nil || !got.Complete || got.States != 5 || got.Steps != 5 || got.Runs != 2 {
			t.Fatal(got, err)
		}
	}
	start := m.Resume(m.Initial, st.Choice{Label: "owner"})
	var saved [2]worldSSA
	for n := range saved {
		saved[n] = m.Resume(start, st.Choice{Label: "capacity", Variant: n})
	}
	if saved[0] == saved[1] {
		t.Fatal("merged distinct alias relationships")
	}
	for _, n := range []int{1, 0, 1} {
		s := m.Resume(saved[n], st.Choice{Label: "compare"})
		if s.W0 != (n == 1) || s.W1 != 7*n {
			t.Fatal(n, s)
		}
	}
}
