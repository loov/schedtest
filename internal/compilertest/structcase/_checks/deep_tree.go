package structcase

import (
	"testing"
	"unsafe"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Resume(m.Initial, st.Choice{Label: "caller"})
	first := s.Actors[0]
	if first.Caller.Depth != 0 || unsafe.Sizeof(first.Caller.Returns) != 6 {
		t.Fatal("wrong stack capacity or first depth", first)
	}
	s = m.Resume(s, st.Choice{Label: "leaf"})
	var pc [2]int
	for i := range 64 {
		f := s.Actors[0]
		if f.PC != first.PC || f.Caller.PC == first.Caller.PC || f.Caller.Depth != 6 {
			t.Fatal("wrong leaf or caller", i, f)
		}
		// In a depth-first traversal each bit selects the suspended
		// call at that level, from the root to the leaf.
		for j, saved := range f.Caller.Returns {
			bit := i >> (5 - j) & 1
			if pc[bit] == 0 {
				pc[bit] = int(saved)
			}
			if int(saved) != pc[bit] || int(saved) == pc[1-bit] {
				t.Fatal("wrong pending return", i, j, f)
			}
		}
		s = m.Resume(s, st.Choice{Label: "leaf"})
	}
	if err := m.Check(s); err != nil || s.Actors[0] != (frameSSA{PC: -1}) {
		t.Fatal("wrong result or retained stack", s, err)
	}
}
