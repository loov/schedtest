package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Resume(m.Initial, st.Choice{Label: "tree"})
	leafPC := s.Actors[0].PC
	// The four leaves visit left/left, left/right, right/left and
	// right/right. The first call at either depth resumes at the same
	// place, distinct from the second call in the addition.
	var pc [2]int
	for leaf := range 4 {
		f := s.Actors[0]
		if f.PC != leafPC || f.Caller.Depth != 2 || len(f.Caller.Stack) != 2 {
			t.Fatal("expected one leaf PC and two stack entries", leaf, f)
		}
		for i, site := range [2]int{leaf / 2, leaf % 2} {
			saved := int(f.Caller.Returns[i])
			if pc[site] == 0 {
				pc[site] = saved
			}
			if saved == 0 || saved != pc[site] || saved == pc[1-site] {
				t.Fatal("wrong return destination", leaf, i, pc, f)
			}
		}
		if label, n := m.Offer(s, 0); label != "leaf" || n != 1 {
			t.Fatal(leaf, label, n)
		}
		s = m.Resume(s, st.Choice{Label: "leaf"})
	}
	if err := m.Check(s); err != nil || s.Actors[0] != (frameSSA{PC: -1}) {
		t.Fatal("wrong tree sum or retained frame", err, s)
	}
}
