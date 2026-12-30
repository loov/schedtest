package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestStackResultLayout(t *testing.T) {
	m := frame_StackResult_machineSSA()
	step := func(s frame_StackResult_worldSSA, id int) frame_StackResult_worldSSA {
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
		if done.Actors[first].PC >= 0 || done.Roots[first] != (frame_StackResult_rootsSSA{}) {
			t.Fatal("retained returned pointer", first, done)
		}
	}
}

func TestStackPointerCallersLayout(t *testing.T) {
	m := frame_StackPointerCallers_machineSSA()
	step := func(s frame_StackPointerCallers_worldSSA, id int) frame_StackPointerCallers_worldSSA {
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
		if done.Actors[first].Caller != (frame_StackPointerCallers_callerSSA{}) || done.Roots[first] != (frame_StackPointerCallers_rootsSSA{}) {
			t.Fatal("retained dead caller or roots", first, done)
		}
	}
}

func TestStackPrivateCallersLayout(t *testing.T) {
	m := frame_StackPrivateCallers_machineSSA()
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

func TestPublishDepthLayout(t *testing.T) {
	m := frame_PublishDepth_machineSSA()
	step := func(s frame_PublishDepth_worldSSA, variant int) frame_PublishDepth_worldSSA {
		t.Helper()
		label, n := m.Offer(s, 0)
		if variant >= n {
			t.Fatal("missing choice", label, n, s)
		}
		return m.Resume(s, st.Choice{Label: label, Variant: variant})
	}
	leaf := step(m.Initial, 0)
	inner := step(leaf, 0)
	for i := range 2 {
		outer := step(inner, i)
		if inner.Actors[0].Caller.Depth != 1 || outer.Actors[0].Caller.Depth != 0 {
			t.Fatal("wrong return depth", inner, outer)
		}
		for j := range 2 {
			published := step(outer, j)
			// Only the middle level has right[0] as its parameter.
			// Each retained array also reserves a one-past-end slot.
			off := 1
			if i == 1 && j == 0 {
				off = 0
			}
			if int(frame_PublishDepth_unpackSSA(published.W0[0]).off) != off || published.W2+published.W4 != 2+off {
				t.Fatal("wrong selected address or retained dead array", i, j, published)
			}
			step(published, 0)
		}
	}
}
