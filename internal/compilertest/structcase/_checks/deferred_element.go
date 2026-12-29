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
			t.Fatal("missing step", id, s)
		}
		next := m.Resume(s, st.Choice{Actor: id, Label: label})
		if err := m.Check(next); err != nil {
			t.Fatal(id, err, next)
		}
		return next
	}
	for first := range 2 {
		second := 1 - first
		s := step(m.Initial, first)
		for i, pause := range []string{"adjust", "adjust", "adjust", "returned"} {
			if label, _ := m.Offer(s, first); label != pause {
				t.Fatal("wrong return pause", first, i, label, pause)
			}
			// Publish before and after each return. Moving the first
			// writer's array must commute with its stores and cleanup.
			next := step(s, first)
			early := step(step(s, second), first)
			late := step(next, second)
			if early != late {
				t.Fatal("return changed after relocation", first, i, early, late)
			}
			s = next
		}
	}
}
