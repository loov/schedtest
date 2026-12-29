package slices

import (
	st "github.com/loov/schedtest"
	"testing"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	for _, label := range []string{"user", "extend", "write"} {
		s = m.Resume(s, st.Choice{Label: label})
	}
	if s.W0[256] != 17 || s.W0[0] != 7 {
		t.Fatal(s.W0)
	}
	if _, err := m.Explore(st.Options{Compact: true, Audit: true}); err != nil {
		t.Fatal(err)
	}
}
