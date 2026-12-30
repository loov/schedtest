package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestDeferredPairResults(t *testing.T) {
	t.Run("inline", func(t *testing.T) {
		checkDeferredPair(t, fixed_DeferredPair_machineSSA(), func(s fixed_DeferredPair_worldSSA) [4]int { return s.W0 })
	})
	t.Run("frame", func(t *testing.T) {
		checkDeferredPair(t, frame_DeferredPair_machineSSA(), func(s frame_DeferredPair_worldSSA) [4]int { return s.W0 })
	})
}

func checkDeferredPair[S comparable](t *testing.T, m st.Machine[S], results func(S) [4]int) {
	for bits := range 16 {
		s := m.Initial
		step := func(label string, count, variant int) {
			t.Helper()
			if got, n := m.Offer(s, 0); got != label || n != count {
				t.Fatal("wrong defer order", label, count, got, n)
			}
			s = m.Resume(s, st.Choice{Label: label, Variant: variant})
		}
		step("caller", 1, 0)
		var d [4]int
		for i := range d {
			d[i] = (bits >> i) & 1
			step("delta", 2, d[i])
			step("combine", 1, 0)
		}
		// Each combine doubles the swapped first result and adds
		// the adjusted second. Only the last delta touches the new pair.
		want := [4]int{
			34 + 5*d[0] + 3*d[1] + d[2],
			14 + 3*d[0] + d[1] + d[2],
			5 + d[3],
			1 + d[3],
		}
		if got := results(s); got != want {
			t.Fatal("wrong deferred results", d, got, want)
		}
	}
}

func TestDeferredElementPublication(t *testing.T) {
	t.Run("inline", func(t *testing.T) { checkDeferredElement(t, fixed_DeferredElement_machineSSA()) })
	t.Run("frame", func(t *testing.T) { checkDeferredElement(t, frame_DeferredElement_machineSSA()) })
}

func checkDeferredElement[S comparable](t *testing.T, m st.Machine[S]) {
	step := func(s S, id int) S {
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

func TestDeferredElementStack(t *testing.T) {
	m := frame_DeferredElement_machineSSA()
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
		if depth == 0 && s.Roots[0].Stack != (frame_DeferredElement_rootsSSA{}).Stack {
			t.Fatal("popped root still live", s)
		}
	}
}
