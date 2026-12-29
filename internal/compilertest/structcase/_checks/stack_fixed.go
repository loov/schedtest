package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	left, right := m.Access(s, 1), m.Access(s, 2)
	if left.Unknown || right.Unknown || left.Write&right.Write != 0 {
		t.Fatal("expected independent array writers", left, right)
	}
	for _, step := range []struct {
		label              string
		depth, left, right int
	}{
		{"caller", 0, 2, 0},
		{"push", 1, 2, 1},
		{"push", 2, 2, 1},
		{"leaf", 1, 2, 3},
		{"wrote", 0, 6, 3},
		{"wrote", 0, 6, 3},
	} {
		label, n := m.Offer(s, 0)
		if label != step.label || n != 1 {
			t.Fatal(step, label, n)
		}
		// Check the conflict made by this particular invocation even
		// when a shared PC also covers the other writer's array.
		a := m.Access(s, 0)
		if a.Unknown || s.W0[1] != step.left && a.Write&left.Write == 0 || s.W1[0] != step.right && a.Write&right.Write == 0 {
			t.Fatal("lost recursive store", step, a, left, right)
		}
		s = m.Resume(s, st.Choice{Label: label})
		if s.Actors[0].Caller.Depth != step.depth || s.W0 != [2]int{0, step.left} || s.W1 != [2]int{step.right, 0} {
			t.Fatal("wrong backing or offset", step, s)
		}
	}
}
