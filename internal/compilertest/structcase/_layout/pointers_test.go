package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestPointerDepthLayout(t *testing.T) {
	t.Run("inline", func(t *testing.T) {
		checkPointerDepth(t, fixed_PointerDepth_machineSSA(), false, func(s fixed_PointerDepth_worldSSA) [3][3]int {
			return [3][3]int{s.W0, s.W1, s.W2}
		})
	})
	t.Run("frame", func(t *testing.T) {
		checkPointerDepth(t, frame_PointerDepth_machineSSA(), true, func(s frame_PointerDepth_worldSSA) [3][3]int {
			return [3][3]int{s.W0, s.W1, s.W2}
		})
	})
}

func checkPointerDepth[S comparable](t *testing.T, m st.Machine[S], shared bool, arrays func(S) [3][3]int) {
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
		{"leaf", 1, 37, shared},
		{"back", 2, 37, shared},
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
		if arrays(s) != [3][3]int{{}, {step.middle}, {1: step.right}} {
			t.Fatal("wrong backing or offset", step, s)
		}
	}
}

func TestPointerResultsLayout(t *testing.T) {
	m := frame_PointerResults_machineSSA()
	s := m.Initial
	writer := m.Access(s, 1)
	for _, label := range []string{"caller", "leaf", "back", "back", "back", "back", "back"} {
		s = m.Resume(s, st.Choice{Label: label})
	}
	first := m.Access(s, 0)
	if writer.Unknown || first.Unknown || first.Write&writer.Write == 0 || first.Read&writer.Write == 0 {
		t.Fatal("first result lost the right array", first, writer)
	}
	s = m.Resume(s, st.Choice{Label: "first"})
	s = m.Resume(s, st.Choice{Label: "second"})
	if s.W0 != [2]int{30, 0} || s.W1 != [2]int{0, 15} {
		t.Fatal("wrong pointer results", s)
	}
}
