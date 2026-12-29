package structcase

import (
	"testing"
	"unsafe"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	// The landing, depth and three live actor values suffice.
	if size := unsafe.Sizeof(callerSSA{}); size > 5*unsafe.Sizeof(int(0)) {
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
		if f := s.Actors[0]; f.Caller != (callerSSA{}) {
			t.Fatal("retained caller", f)
		}
		step("done", 0)
	}
}
