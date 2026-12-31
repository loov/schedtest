package structcase

import (
	"testing"
	"unsafe"

	"github.com/loov/schedtest"
)

func TestRecursionLayout(t *testing.T) {
	m := snapshot_Recursion_machineSSA()
	state := m.Initial
	step := func(label string, variant int) {
		t.Helper()
		got, n := m.Offer(state, 0)
		if got != label || variant >= n {
			t.Fatal(label, variant, got, n)
		}
		state = m.Resume(state, schedtest.Choice{Label: label, Variant: variant})
	}
	step("rec", 0)
	step("depth", 3)
	pc := state.Actors[0].pc
	for i := range 3 {
		f := state.Actors[0]
		if f.pc != pc || int(f.depth) != i+1 {
			t.Fatal("expected one recursive body", i, f)
		}
		step("bit", 1)
	}
	if state.Actors[0].depth != 4 {
		t.Fatal("wrong depth at leaf", state)
	}
	step("leaf", 0)
	pc = state.Actors[0].pc
	for i := 2; i >= 0; i-- {
		f := state.Actors[0]
		if f.pc != pc || int(f.depth) != i+1 || f.callers[i+1] != 0 || f.frame8_0[i] != 0 {
			t.Fatal("wrong return or retained a dead frame", i, f)
		}
		step("back", 0)
	}
	if !state.Actors[0].Done() || m.Check(state) != nil {
		t.Fatal("wrong sum", state)
	}
}

func TestDeepSumLayout(t *testing.T) {
	m := snapshot_DeepSum_machineSSA()
	s := m.Initial
	if size := unsafe.Sizeof(s.Actors[0]); size > 32 {
		t.Fatal("oversized countdown stack", size)
	}
	for depth := 16; depth >= 0; depth-- {
		label, n := m.Offer(s, 0)
		if n != 1 {
			t.Fatal(depth, label, n)
		}
		s = m.Resume(s, schedtest.Choice{Label: label})
		if got := int(s.Actors[0].depth); got != depth+1 {
			t.Fatal("expected depth", depth, "got", got)
		}
	}
}

func TestStackChoiceLayout(t *testing.T) {
	m := snapshot_StackChoice_machineSSA()
	// The landing, depth and three live actor values suffice.
	if size := unsafe.Sizeof(m.Initial.Actors[0]); size > 5*unsafe.Sizeof(int(0)) {
		t.Fatal("duplicated a live countdown", size)
	}
	s := m.Initial
	step := func(label string, variant int) {
		t.Helper()
		if got, n := m.Offer(s, 0); got != label || variant >= n {
			t.Fatal("wrong pause", label, variant, got, n)
		}
		s = m.Resume(s, schedtest.Choice{Label: label, Variant: variant})
	}
	step("caller", 0)
	leaf := s.Actors[0].pc
	step("leaf", 0)
	add := s.Actors[0].pc
	for range 3 {
		step("add", 0)
	}
	saved := s
	for _, n := range []int{2, 0, 1} {
		s = saved
		step("depth", n)
		if f := s.Actors[0]; f.pc != leaf || int(f.depth) != n+1 {
			t.Fatal("wrong stack at chosen depth", n, f)
		}
		step("leaf", 0)
		for d := n - 1; d >= 0; d-- {
			if f := s.Actors[0]; f.pc != add || int(f.depth) != d+1 {
				t.Fatal("wrong return", d, f)
			}
			step("add", 0)
		}
		if f := s.Actors[0]; f.pc != leaf || f.depth != 1 {
			t.Fatal("wrong zero-depth call", f)
		}
		step("leaf", 0)
		if f := s.Actors[0]; f.callers != m.Initial.Actors[0].callers || f.depth != 0 {
			t.Fatal("retained caller", f)
		}
		step("done", 0)
	}
}

func TestStackConsumedChoiceLayout(t *testing.T) {
	m := snapshot_StackConsumedChoice_machineSSA()
	for n, want := range []int{6, 7, 9} {
		s := m.Initial
		for i := 0; i < 7+n; i++ {
			label, count := m.Offer(s, 0)
			c := schedtest.Choice{Label: label}
			if i == 5 {
				if label != "depth" || count != 3 {
					t.Fatal("wrong choice", label, count)
				}
				c.Variant = n
			} else if count != 1 {
				t.Fatal("missing pause", s)
			}
			s = m.Resume(s, c)
			f := s.Actors[0]
			for _, slot := range f.callers[f.depth:] {
				if slot != 0 {
					t.Fatal("retained depth", s)
				}
			}
		}
		if label, count := m.Offer(s, 0); label != "done" || count != 1 || s.Shared.X0 != want {
			t.Fatal("wrong sum", n, want, s)
		}
	}
}
