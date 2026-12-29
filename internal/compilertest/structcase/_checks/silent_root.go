package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Resume(m.Initial, st.Choice{Label: "caller"})
	if label, count := m.Offer(s, 0); label != "branch" || count != 1 {
		t.Fatal("wrong pause", label, count)
	}
	branch, writer := m.Access(s, 0), m.Access(s, 1)
	if branch.Unknown || writer.Unknown || branch.Read&writer.Write == 0 || branch.Write&writer.Write == 0 {
		t.Fatal("lost access after silent return", branch, writer)
	}
	b := st.Choice{Label: "branch"}
	w := st.Choice{Actor: 1, Label: "writer"}
	after := m.Resume(m.Resume(s, b), w).W0
	before := m.Resume(m.Resume(s, w), b).W0
	if after != [2]int{0, 7} || before != [2]int{0, 10} {
		t.Fatal("wrong stores after silent return", after, before)
	}
}
