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
		s = m.Resume(s, st.Choice{Actor: id, Label: label})
		if err := m.Check(s); err != nil {
			t.Fatal(id, err, s)
		}
		return s
	}
	for first := range 2 {
		second := 1 - first
		start := step(m.Initial, first)
		back := step(start, first)
		next := step(back, first)
		a, b := start.Actors[first], next.Actors[first]
		if a.PC != b.PC || a.Caller.PC == b.Caller.PC || a.Caller.Depth != 1 || b.Caller.Depth != 2 {
			t.Fatal("wrong leaf or caller", a, b)
		}
		// At the second leaf, only the saved first result still
		// points to this writer's allocation after publication.
		both := step(next, second)
		if both.Roots[first] == next.Roots[first] || both != step(step(back, second), first) {
			t.Fatal("wrong relocation across return", first, both)
		}
		for d := 1; d >= 0; d-- {
			both = step(both, first)
			f := both.Actors[first]
			if f.PC != back.Actors[first].PC || f.Caller.PC != b.Caller.PC || f.Caller.Depth != d {
				t.Fatal("wrong recursive return", d, f)
			}
		}
		done := step(both, first)
		if done.Actors[first].Caller != (callerSSA{}) || done.Roots[first] != (rootsSSA{}) {
			t.Fatal("retained dead caller or roots", first, done)
		}
	}
}
