package structcase

import (
	"testing"
	"unsafe"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	if size := unsafe.Sizeof(stackRootsSSA{}); size > 2*unsafe.Sizeof(addrSSA{}) {
		t.Fatal("expected at most two saved addresses per level", size)
	}
	step := func(s worldSSA, id int) worldSSA {
		t.Helper()
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal("missing pause", id, s)
		}
		s = m.Resume(s, st.Choice{Actor: id, Label: label})
		if err := m.Check(s); err != nil {
			t.Fatal(id, err, s)
		}
		return s
	}
	for id := range m.Actors {
		s := step(m.Initial, id)
		pc := s.Actors[id].PC
		for i := range 4 {
			f := s.Actors[id]
			if f.PC != pc || f.Caller.Depth != 2 || len(f.Caller.Returns) != 2 {
				t.Fatal("wrong tree depth", i, f)
			}
			for depth, side := range [2]int{i / 2, i % 2} {
				if side == 1 && s.Roots[id].Stack[depth].R1 != (addrSSA{}) {
					t.Fatal("right call retained a dead address", i, depth, s)
				}
			}
			// Publish before and after each return. Collection must
			// update the same addresses in the two occupied levels.
			next := step(s, id)
			if step(next, 1-id) != step(step(s, 1-id), id) {
				t.Fatal("return changed after relocation", id, i, s)
			}
			s = next
		}
		if s.Roots[id].Stack != (rootsSSA{}).Stack || s.Actors[id].Caller != (callerSSA{}) {
			t.Fatal("retained caller after both returns", id, s)
		}
		step(step(s, 1-id), id)
	}
}
