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
	s := m.Initial
	for _, label := range []string{"writer", "again", "observe"} {
		s = m.Resume(s, st.Choice{Label: label})
	}
	if s.W1 != 437 || s.W2.addr.base == s.W3.addr.base || s.W3.addr.off != 1 {
		t.Fatal(s)
	}
}
