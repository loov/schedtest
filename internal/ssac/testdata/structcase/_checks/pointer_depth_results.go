package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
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
