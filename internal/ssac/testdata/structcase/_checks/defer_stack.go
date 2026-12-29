package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	pc := -1
	for _, depth := range []int{2, 1, 0} {
		label, n := m.Offer(s, 0)
		if n != 1 {
			t.Fatal("missing pause", s)
		}
		s = m.Resume(s, st.Choice{Label: label})
		f := s.Actors[0]
		if f.Caller.Depth != depth {
			t.Fatal("wrong deferred frame", depth, f)
		}
		if depth == 1 {
			pc = f.PC
		}
		if depth == 0 && f.PC != pc {
			t.Fatal("expected a shared return PC", pc, f)
		}
		if depth == 0 && s.Roots[0].Stack != (rootsSSA{}).Stack {
			t.Fatal("popped root still live", s)
		}
	}
}
