package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	step := func(s worldSSA, id int) worldSSA {
		t.Helper()
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal("missing pause", id, s)
		}
		next := m.Resume(s, st.Choice{Actor: id, Label: label})
		if err := m.Check(next); err != nil {
			t.Fatal(err, id, next)
		}
		return next
	}
	depths := [2]int{2, 1}
	if m.Actors == 2 {
		depths = [2]int{1, 2}
	}
	for id := range m.Actors {
		s := step(m.Initial, id)
		first := s.Actors[id]
		backPC := -1
		for call, n := range depths {
			leaf := s.Actors[id]
			if first.PC != leaf.PC || call == 1 && first.Caller.PC == leaf.Caller.PC {
				t.Fatal("wrong leaf or destination", first, leaf)
			}
			for depth := n; depth >= 0; depth-- {
				f := s.Actors[id]
				if f.Caller.Depth != depth || f.Caller.PC != leaf.Caller.PC {
					t.Fatal("lost caller", call, depth, f)
				}
				if depth < n {
					if backPC < 0 {
						backPC = f.PC
					}
					if backPC != f.PC {
						t.Fatal("expected one recursive return PC", backPC, f)
					}
				}
				next := step(s, id)
				// Move the array on each side of the return. The
				// tuple must still select the same actor's elements.
				if m.Actors == 2 && step(next, 1-id) != step(step(s, 1-id), id) {
					t.Fatal("publication changed a return", id, call, depth, s)
				}
				s = next
			}
		}
		// The first scalar result can still use its reserved field
		// while the actor is parked after the second return.
		if c := s.Actors[id].Caller; c.PC != 0 || c.Depth != 0 {
			t.Fatal("retained return destination", s)
		}
		if m.Actors == 2 {
			s = step(s, 1-id)
		}
		if done := step(s, id); done.Actors[id] != (frameSSA{PC: -1}) {
			t.Fatal("expected completed actor", id, done)
		}
	}
}
