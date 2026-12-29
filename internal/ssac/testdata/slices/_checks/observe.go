package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	if got, err := m.Explore(st.Options{Verify: true}); err != nil || !got.Complete {
		t.Fatal(got, err)
	}
	s := m.Initial
	for i := range 2 {
		label, _ := m.Offer(s, i)
		s = m.Resume(s, st.Choice{Actor: i, Label: label})
		if s.W0[256] != i+1 || m.Check(s) != nil {
			t.Fatal(s)
		}
	}
	s.W0[256]++
	if m.Check(s) == nil {
		t.Fatal("invariant missed the third write")
	}
}
