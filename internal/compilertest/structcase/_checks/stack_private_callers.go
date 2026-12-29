package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	for i, depth := range []int{1, 0, 2, 1, 0, 0} {
		label, n := m.Offer(s, 0)
		if n != 1 {
			t.Fatal("missing pause", i, s)
		}
		s = m.Resume(s, st.Choice{Label: label})
		var local, saved [2]int
		if i < 5 {
			local[1] = 7
			if i >= 2 {
				saved[0] = 8
			}
		}
		f := s.Actors[0]
		if f.Caller.Depth != depth || f.data1 != local || f.data2 != saved {
			t.Fatal("wrong private arrays", i, local, saved, f)
		}
	}
}
