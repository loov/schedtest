package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestStackFixedRootsLayout(t *testing.T) {
	m := snapshot_StackFixedRoots_machineSSA()
	s := m.Initial
	left, right := m.Access(s, 1), m.Access(s, 2)
	if left.Unknown || right.Unknown || left.Write == 0 || right.Write == 0 {
		t.Fatal("missing array writers", left, right)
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
		{"wrote", -1, 6, 3},
	} {
		label, n := m.Offer(s, 0)
		if label != step.label || n != 1 {
			t.Fatal(step, label, n)
		}
		// Check the conflict made by this particular invocation even
		// when a shared PC also covers the other writer's array.
		a := m.Access(s, 0)
		if a.Unknown || s.Shared.X0[1] != step.left && a.Write&left.Write == 0 || s.Shared.X1[0] != step.right && a.Write&right.Write == 0 {
			t.Fatal("lost recursive store", step, a, left, right)
		}
		s = m.Resume(s, schedtest.Choice{Label: label})
		if int(s.Actors[0].depth) != step.depth+1 || s.Shared.X0 != [2]int{0, step.left} || s.Shared.X1 != [2]int{step.right, 0} {
			t.Fatal("wrong backing or offset", step, s)
		}
	}
}
