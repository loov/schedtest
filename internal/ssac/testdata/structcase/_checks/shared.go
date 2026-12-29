package structcase

import (
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	m := machineSSA()
	state := m.Initial
	step := func(label string, variant int) {
		t.Helper()
		got, n := m.Offer(state, 0)
		if got != label || variant >= n {
			t.Fatal(label, variant, got, n)
		}
		state = m.Resume(state, st.Choice{Label: label, Variant: variant})
	}
	step("caller", 0)
	step("input", 1)
	first := state
	step("left", 1)
	commit := state
	step("commit", 0)
	check := func(prev worldSSA) {
		t.Helper()
		a, b := prev.Actors[0], state.Actors[0]
		if a.PC != b.PC || a.Caller.PC == b.Caller.PC {
			t.Fatal("expected one helper PC and two return PCs", a, b)
		}
	}
	check(first)
	step("left", 0)
	check(commit)
	secondCommit := state
	step("commit", 0)
	if state.W0 != 3 || state.W1 != 4 {
		t.Fatal("wrong return values", state)
	}
	for _, s := range []worldSSA{commit, secondCommit} {
		if access := m.Access(s, 0); access.Unknown || access.Write&3 != 3 {
			t.Fatal("missing writes after shared return", access)
		}
	}
}
