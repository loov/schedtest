package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	writer := m.Access(s, 1)
	if writer.Unknown || writer.Write == 0 {
		t.Fatal("missing right array writer", writer)
	}
	for _, step := range []struct {
		label         string
		middle, right int
		conflict      bool
	}{
		{"caller", 0, 0, false},
		{"leaf", 0, 1, true},
		{"back", 0, 2, true},
		{"back", 0, 4, true},
		{"back", 0, 7, true},
		{"back", 0, 11, true},
		{"back", 0, 16, true},
		{"back", 0, 22, true},
		{"back", 0, 29, true},
		{"back", 0, 37, true},
		// Shared leaf and back PCs cover both callers. The actor's
		// return sites still have separate results and access masks.
		{"leaf", 1, 37, sharedSSA},
		{"back", 2, 37, sharedSSA},
		{"first", 2, 47, true},
		{"second", 22, 47, false},
	} {
		label, n := m.Offer(s, 0)
		if label != step.label || n != 1 {
			t.Fatal(step, label, n)
		}
		a := m.Access(s, 0)
		if a.Unknown || (a.Write&writer.Write != 0) != step.conflict || (a.Read&writer.Write != 0) != step.conflict {
			t.Fatal("wrong conflict with right array", step, a, writer)
		}
		s = m.Resume(s, st.Choice{Label: label})
		if s.W0 != [3]int{} || s.W1 != [3]int{step.middle} || s.W2 != [3]int{1: step.right} {
			t.Fatal("wrong backing or offset", step, s)
		}
	}
}
