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
		leaf := step(m.Initial, first)
		back := step(leaf, first)
		if leaf.Actors[first].Caller.Depth != 2 || back.Actors[first].Caller.Depth != 1 {
			t.Fatal("wrong return depth", leaf, back)
		}
		// Move the published array while the first return value is
		// parked, then replay with publication before the return.
		both := step(back, second)
		if both.Roots[first].Stack[0].R0 == back.Roots[first].Stack[0].R0 {
			t.Fatal("publication did not move the saved address", first, both)
		}
		if both != step(step(leaf, second), first) {
			t.Fatal("inconsistent return after relocation", first, both)
		}
		outer := step(both, first)
		f := outer.Actors[first]
		if f.PC != back.Actors[first].PC || f.Caller.Depth != 0 {
			t.Fatal("expected the same return PC for the fixed address", first, f)
		}
		received := step(outer, first)
		// The actor keeps the result and its view across another
		// pause. Delay the competing publication until that point.
		late := step(step(step(back, first), first), second)
		if received != late {
			t.Fatal("inconsistent actor result", received, late)
		}
		done := step(received, first)
		if done.Actors[first].PC >= 0 || done.Roots[first] != (rootsSSA{}) {
			t.Fatal("retained returned pointer", first, done)
		}
	}
}
