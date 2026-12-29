package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Resume(m.Initial, st.Choice{Label: "caller"})
	left := s.Actors[0]
	if left.data0 != [2]int{11, 0} || left.data1 != [2]int{0, 13} {
		t.Fatal("lost array before first return", s)
	}
	s = m.Resume(s, st.Choice{Label: "leaf"})
	right := s.Actors[0]
	if left.PC != right.PC || left.Caller.Returns[0] == right.Caller.Returns[0] {
		t.Fatal("wrong return destination", left, right)
	}
	if right.data0 != [2]int{} || right.data1 != [2]int{0, 13} {
		t.Fatal("inactive slot retained private backing zero", s)
	}
}
