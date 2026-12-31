package structcase

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestChosenExitLayout(t *testing.T) {
	m := snapshot_ChosenExit_machineSSA()
	writer := m.Access(m.Initial, 1)
	if writer.Unknown || writer.Write == 0 {
		t.Fatal("missing competing writer", writer)
	}
	step := func(s snapshot_ChosenExit_worldSSA, label string, n, k int, writes uint64) snapshot_ChosenExit_worldSSA {
		t.Helper()
		if got, count := m.Offer(s, 0); got != label || count != n {
			t.Fatal("wrong pause", label, got, count)
		}
		if access := m.Access(s, 0); access.Unknown || access.Write&writes != writes {
			t.Fatal("wrong return store", label, access, writes)
		}
		return m.Resume(s, schedtest.Choice{Label: label, Variant: k})
	}
	s := step(m.Initial, "caller", 1, 0, 0)
	for _, want := range []int{30, 23, 15} {
		if got := step(s, "stop", 2, 1, writer.Write); got.Shared.X0 != want {
			t.Fatal("wrong early return", want, got)
		}
		s = step(s, "stop", 2, 0, writer.Write)
	}
	for i, label := range []string{"low", "high"} {
		leaf := step(s, "base", 2, i, 0)
		if got := step(leaf, label, 1, 0, writer.Write); got.Shared.X0 != 8+i {
			t.Fatal("wrong leaf result", label, got)
		}
	}
}

func TestMixedExitDepthsLayout(t *testing.T) {
	m := snapshot_MixedExitDepths_machineSSA()
	s := m.Initial
	left, right := m.Access(s, 1), m.Access(s, 2)
	if left.Unknown || right.Unknown || left.Write == 0 || right.Write == 0 {
		t.Fatal("missing writers", left, right)
	}
	step := func(label string, writes uint64) {
		t.Helper()
		if got, count := m.Offer(s, 0); got != label || count != 1 {
			t.Fatal("wrong pause", label, got, count)
		}
		if access := m.Access(s, 0); access.Unknown || access.Write&writes != writes {
			t.Fatal("wrong return store", label, access, writes)
		}
		s = m.Resume(s, schedtest.Choice{Label: label})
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
	if s.Shared.X0 != 2 || s.Shared.X1 != 27 {
		t.Fatal("wrong results", s)
	}
	writer := schedtest.Choice{Actor: 2, Label: "right"}
	if m.Resume(s, writer).Shared.X1 != -1 || m.Resume(m.Resume(saved, writer), schedtest.Choice{Label: "branch"}).Shared.X1 != 27 {
		t.Fatal("lost competing writer")
	}
}

func TestSharedReturnsLayout(t *testing.T) {
	m := snapshot_SharedReturns_machineSSA()
	state := m.Initial
	step := func(label string, variant int) {
		t.Helper()
		got, n := m.Offer(state, 0)
		if got != label || variant >= n {
			t.Fatal(label, variant, got, n)
		}
		state = m.Resume(state, schedtest.Choice{Label: label, Variant: variant})
	}
	step("caller", 0)
	step("input", 1)
	first := state
	step("left", 1)
	commit := state
	step("commit", 0)
	check := func(prev snapshot_SharedReturns_worldSSA) {
		t.Helper()
		a, b := prev.Actors[0], state.Actors[0]
		if a.pc != b.pc || a.callers[0] == b.callers[0] {
			t.Fatal("expected one helper PC and two return PCs", a, b)
		}
	}
	check(first)
	step("left", 0)
	check(commit)
	secondCommit := state
	step("commit", 0)
	if state.Shared.X0 != 3 || state.Shared.X1 != 4 {
		t.Fatal("wrong return values", state)
	}
	for _, s := range []snapshot_SharedReturns_worldSSA{commit, secondCommit} {
		if access := m.Access(s, 0); access.Unknown || access.Write == 0 {
			t.Fatal("missing writes after shared return", access)
		}
	}
}

func TestStackWriteLayout(t *testing.T) {
	m := snapshot_StackWrite_machineSSA()
	s := m.Initial
	for _, label := range []string{"caller", "leaf", "add", "add"} {
		if got, n := m.Offer(s, 0); got != label || n != 1 {
			t.Fatal(label, got, n)
		}
		if label == "add" {
			// Returning from the root writes x within this step.
			// Both instances of the shared PC must cover that write.
			a := m.Access(s, 0)
			b := m.Access(s, 1)
			if a.Unknown || b.Unknown || a.Write&b.Write == 0 {
				t.Fatal("lost the conflicting return store", a, b)
			}
		}
		s = m.Resume(s, schedtest.Choice{Label: label})
	}
}
