package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	s := m.Initial
	left, right := m.Access(s, 1), m.Access(s, 2)
	if left.Unknown || right.Unknown || left.Write == 0 || right.Write == 0 || left.Write&right.Write != 0 {
		t.Fatal("expected disjoint writers", left, right)
	}
	step := func(label string, writes uint64) {
		t.Helper()
		if got, count := m.Offer(s, 0); got != label || count != 1 {
			t.Fatal("wrong pause", label, got, count)
		}
		if access := m.Access(s, 0); access.Unknown || access.Write != writes {
			t.Fatal("wrong return store", label, access, writes)
		}
		s = m.Resume(s, st.Choice{Label: label})
	}
	// The shared branch can return to y through a silent child. It
	// cannot reach x because the first call has only one level.
	step("caller", left.Write)
	step("branch", right.Write)
	step("leaf", left.Write|right.Write)
	step("between", right.Write)
	step("branch", right.Write)
	saved := s
	step("branch", right.Write)
	if s.W0 != 2 || s.W1 != 27 {
		t.Fatal("wrong results", s)
	}
	writer := st.Choice{Actor: 2, Label: "right"}
	if m.Resume(s, writer).W1 != -1 || m.Resume(m.Resume(saved, writer), st.Choice{Label: "branch"}).W1 != 27 {
		t.Fatal("lost competing writer")
	}
}
