package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	if got, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil || !got.Complete {
		t.Fatal(got, err)
	}
	s := m.Resume(m.Initial, st.Choice{Label: "writer"})
	if s.W0 != [2]int{1} || s.W1 != (sliceSSA{addrSSA{0, 0}, 1, 2}) || s.W3 != 0 {
		t.Fatal(s)
	}
}
