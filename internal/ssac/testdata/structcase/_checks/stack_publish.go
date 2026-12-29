package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	step := func(s worldSSA, variant int) worldSSA {
		t.Helper()
		label, n := m.Offer(s, 0)
		if variant >= n {
			t.Fatal("missing choice", label, n, s)
		}
		return m.Resume(s, st.Choice{Label: label, Variant: variant})
	}
	leaf := step(m.Initial, 0)
	inner := step(leaf, 0)
	for i := range 2 {
		outer := step(inner, i)
		if inner.Actors[0].Caller.Depth != 1 || outer.Actors[0].Caller.Depth != 0 {
			t.Fatal("wrong return depth", inner, outer)
		}
		for j := range 2 {
			published := step(outer, j)
			// Only the middle level has right[0] as its parameter.
			// Each retained array also reserves a one-past-end slot.
			off := 1
			if i == 1 && j == 0 {
				off = 0
			}
			if int(unpackSSA(published.W0[0]).off) != off || published.W2+published.W4 != 2+off {
				t.Fatal("wrong selected address or retained dead array", i, j, published)
			}
			step(published, 0)
		}
	}
}
