package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{Verify: true}, {Compact: true, Audit: true}} {
		if got, err := m.Explore(opts); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
	}
	s := m.Initial
	if s.W2 != [3]addrSSA{{1, 0}, {2, 1}, {}} {
		t.Fatal(s)
	}
	s = m.Resume(s, st.Choice{Label: "writer"})
	if s.W2[0] != s.W2[2] {
		t.Fatal(s)
	}
	s = m.Resume(s, st.Choice{Label: "write"})
	if s.W0 != 2 || s.W1[1] != 3 || s.W2[0] != (addrSSA{}) || !s.W3[0] {
		t.Fatal(s)
	}
	s.W1[1]++
	if m.Check(s) == nil {
		t.Fatal("invariant missed indirect write")
	}
}
