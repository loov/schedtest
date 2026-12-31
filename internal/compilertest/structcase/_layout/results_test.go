package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestStackResultLayout(t *testing.T) {
	m := snapshot_StackResult_machineSSA()
	step := func(s snapshot_StackResult_worldSSA, id int) snapshot_StackResult_worldSSA {
		t.Helper()
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal("missing step", id, s)
		}
		next := m.Resume(s, schedtest.Choice{Actor: id, Label: label})
		if err := m.Check(next); err != nil {
			t.Fatal(id, err, next)
		}
		return next
	}
	for first := range 2 {
		second := 1 - first
		leaf := step(m.Initial, first)
		back := step(leaf, first)
		if int(leaf.Actors[first].depth) != 2+1 || int(back.Actors[first].depth) != 1+1 {
			t.Fatal("wrong return depth", leaf, back)
		}
		// Move the published array while the first return value is
		// parked, then replay with publication before the return.
		both := step(back, second)
		if both != step(step(leaf, second), first) {
			t.Fatal("inconsistent return after relocation", first, both)
		}
		outer := step(both, first)
		f := outer.Actors[first]
		if f.pc != back.Actors[first].pc || int(f.depth) != 0+1 {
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
		if done.Actors[first].depth != 0 {
			t.Fatal("retained returned pointer", first, done)
		}
	}
}

func TestStackPointerCallersLayout(t *testing.T) {
	m := snapshot_StackPointerCallers_machineSSA()
	step := func(s snapshot_StackPointerCallers_worldSSA, id int) snapshot_StackPointerCallers_worldSSA {
		t.Helper()
		label, n := m.Offer(s, id)
		if n != 1 {
			t.Fatal("missing pause", id, s)
		}
		s = m.Resume(s, schedtest.Choice{Actor: id, Label: label})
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
		if a.pc != b.pc || a.callers[0] == b.callers[0] || int(a.depth) != 1+1 || int(b.depth) != 2+1 {
			t.Fatal("wrong leaf or caller", a, b)
		}
		// At the second leaf, only the saved first result still
		// points to this writer's allocation after publication.
		both := step(next, second)
		if both != step(step(back, second), first) {
			t.Fatal("wrong relocation across return", first, both)
		}
		for d := 1; d >= 0; d-- {
			both = step(both, first)
			f := both.Actors[first]
			if f.pc != back.Actors[first].pc || f.callers[0] != b.callers[0] || int(f.depth) != d+1 {
				t.Fatal("wrong recursive return", d, f)
			}
		}
		done := step(both, first)
		if done.Actors[first].depth != 0 {
			t.Fatal("retained dead caller or roots", first, done)
		}
	}
}

func TestStackPrivateCallersLayout(t *testing.T) {
	m := snapshot_StackPrivateCallers_machineSSA()
	s := m.Initial
	for i, depth := range []int{2, 1, 3, 2, 1, 0} {
		label, n := m.Offer(s, 0)
		if n != 1 {
			t.Fatal("missing pause", i, s)
		}
		s = m.Resume(s, schedtest.Choice{Label: label})
		var local, saved [2]int
		if i == 5 {
			local[1] = 17
			saved[0] = 8
		} else {
			local[1] = 7
			if i >= 2 {
				saved[0] = 8
			}
		}
		f := s.Actors[0]
		if int(f.depth) != depth || f.local0 != local || f.local1 != saved {
			t.Fatal("wrong private arrays", i, local, saved, f)
		}
	}
}

func TestPublishDepthLayout(t *testing.T) {
	m := snapshot_PublishDepth_machineSSA()
	step := func(s snapshot_PublishDepth_worldSSA, variant int) snapshot_PublishDepth_worldSSA {
		t.Helper()
		label, n := m.Offer(s, 0)
		if variant >= n {
			t.Fatal("missing choice", label, n, s)
		}
		return m.Resume(s, schedtest.Choice{Label: label, Variant: variant})
	}
	leaf := step(m.Initial, 0)
	inner := step(leaf, 0)
	for i := range 2 {
		outer := step(inner, i)
		if int(inner.Actors[0].depth) != 1+1 || int(outer.Actors[0].depth) != 0+1 {
			t.Fatal("wrong return depth", inner, outer)
		}
		for j := range 2 {
			published := step(outer, j)
			// The middle level alone has right[0] as its parameter.
			want := 1
			if i == 1 && j == 0 {
				want = 2
			}
			if published.Actors[0].local0 != want {
				t.Fatal("wrong selected address", i, j, published)
			}
			step(published, 0)
		}
	}
}
