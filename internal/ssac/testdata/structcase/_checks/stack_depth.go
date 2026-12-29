package structcase

import (
	"testing"
	"unsafe"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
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
