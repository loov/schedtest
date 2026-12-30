package structcase

import (
	"testing"
	"unsafe"

	st "github.com/loov/schedtest"
)

func TestRecursionLayout(t *testing.T) {
	m := frame_Recursion_machineSSA()
	state := m.Initial
	step := func(label string, variant int) {
		t.Helper()
		got, n := m.Offer(state, 0)
		if got != label || variant >= n {
			t.Fatal(label, variant, got, n)
		}
		state = m.Resume(state, st.Choice{Label: label, Variant: variant})
	}
	step("rec", 0)
	step("depth", 3)
	pc := state.Actors[0].PC
	for i := range 3 {
		f := state.Actors[0]
		if f.PC != pc || f.Caller.Depth != i {
			t.Fatal("expected one recursive body", i, f)
		}
		step("bit", 1)
	}
	if state.Actors[0].Caller.Depth != 3 {
		t.Fatal("wrong depth at leaf", state)
	}
	step("leaf", 0)
	pc = state.Actors[0].PC
	for i := 2; i >= 0; i-- {
		f := state.Actors[0]
		if f.PC != pc || f.Caller.Depth != i || f.Caller.Stack[i] != (frame_Recursion_stackSSA{}) {
			t.Fatal("wrong return or retained a dead frame", i, f)
		}
		step("back", 0)
	}
	if state.Actors[0].PC >= 0 {
		t.Fatal("wrong sum", state)
	}
}

func TestDeepSumLayout(t *testing.T) {
	m := frame_DeepSum_machineSSA()
	s := m.Initial
	if size := unsafe.Sizeof(s.Actors[0].Caller); size > unsafe.Sizeof(int(0)) {
		t.Fatal("literal countdown retained per-level data", size)
	}
	for depth := 16; depth >= 0; depth-- {
		label, n := m.Offer(s, 0)
		if n != 1 {
			t.Fatal(depth, label, n)
		}
		s = m.Resume(s, st.Choice{Label: label})
		if got := s.Actors[0].Caller.Depth; got != depth {
			t.Fatal("expected depth", depth, "got", got)
		}
	}
}

func TestStackChoiceLayout(t *testing.T) {
	m := frame_StackChoice_machineSSA()
	// The landing, depth and three live actor values suffice.
	if size := unsafe.Sizeof(frame_StackChoice_callerSSA{}); size > 5*unsafe.Sizeof(int(0)) {
		t.Fatal("duplicated a live countdown", size)
	}
	s := m.Initial
	step := func(label string, variant int) {
		t.Helper()
		if got, n := m.Offer(s, 0); got != label || variant >= n {
			t.Fatal("wrong pause", label, variant, got, n)
		}
		s = m.Resume(s, st.Choice{Label: label, Variant: variant})
	}
	step("caller", 0)
	leaf := s.Actors[0].PC
	step("leaf", 0)
	add := s.Actors[0].PC
	for range 3 {
		step("add", 0)
	}
	saved := s
	for _, n := range []int{2, 0, 1} {
		s = saved
		step("depth", n)
		if f := s.Actors[0]; f.PC != leaf || f.Caller.Depth != n {
			t.Fatal("wrong stack at chosen depth", n, f)
		}
		step("leaf", 0)
		for d := n - 1; d >= 0; d-- {
			if f := s.Actors[0]; f.PC != add || f.Caller.Depth != d {
				t.Fatal("wrong return", d, f)
			}
			step("add", 0)
		}
		if f := s.Actors[0]; f.PC != leaf || f.Caller.Depth != 0 {
			t.Fatal("wrong zero-depth call", f)
		}
		step("leaf", 0)
		if f := s.Actors[0]; f.Caller != (frame_StackChoice_callerSSA{}) {
			t.Fatal("retained caller", f)
		}
		step("done", 0)
	}
}

func TestStackConsumedChoiceLayout(t *testing.T) {
	m := frame_StackConsumedChoice_machineSSA()
	for n, want := range []int{6, 7, 9} {
		s := m.Initial
		for i := 0; i < 7+n; i++ {
			label, count := m.Offer(s, 0)
			c := st.Choice{Label: label}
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
			for _, slot := range f.Caller.Stack[f.Caller.Depth:] {
				if slot != (frame_StackConsumedChoice_stackSSA{}) {
					t.Fatal("retained depth", s)
				}
			}
		}
		if label, count := m.Offer(s, 0); label != "done" || count != 1 || s.W0 != want {
			t.Fatal("wrong sum", n, want, s)
		}
	}
}
