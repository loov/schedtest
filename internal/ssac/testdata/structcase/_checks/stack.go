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
		if f.PC != pc || f.Caller.Depth != i || f.Caller.Stack[i] != (stackSSA{}) {
			t.Fatal("wrong return or retained a dead frame", i, f)
		}
		step("back", 0)
	}
	if state.Actors[0].PC >= 0 {
		t.Fatal("wrong sum", state)
	}
}
