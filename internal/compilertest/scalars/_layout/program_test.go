package scalars

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func TestPageHits(t *testing.T) {
	m := snapshot_PageHits_machineSSA()
	for _, compact := range []bool{false, true} {
		stt, err := m.Explore(schedtest.Options{Compact: compact, Audit: compact})
		if err != nil || !stt.Complete || stt.States != 1120 || stt.Steps != 2804 || stt.Runs != 1688 {
			t.Fatal(stt, err)
		}
		reduced, err := m.Explore(schedtest.Options{Symmetry: true, Verify: true, Compact: compact, Audit: compact})
		if err != nil || !reduced.Complete || reduced.SymmetryDropped != "" || reduced.States != 119 || reduced.Steps != 202 {
			t.Fatal(reduced, err)
		}
	}
	step := func(w snapshot_PageHits_worldSSA, i int, label string) snapshot_PageHits_worldSSA {
		if l, n := m.Offer(w, i); l != label || n != 1 {
			t.Fatal(l, n)
		}
		return m.Resume(w, schedtest.Choice{Actor: i, Label: label})
	}
	finish := func(w snapshot_PageHits_worldSSA) snapshot_PageHits_worldSSA {
		return step(step(w, 0, "render"), 0, "store")
	}
	old := step(m.Initial, 0, "handler[0]")
	one := step(step(step(m.Initial, 1, "handler[1]"), 1, "render"), 1, "store")
	newer := step(one, 0, "handler[0]")
	if finish(old).Shared.X0 != 1 || finish(newer).Shared.X0 != 2 || finish(old).Shared.X0 != 1 {
		t.Fatal("wrong continuation")
	}
	m.Check = func(s snapshot_PageHits_worldSSA) error {
		if s.Shared.X0 != s.Shared.X1 {
			return schedtest.Violation("lost hit")
		}
		return nil
	}
	_, err := m.Explore(schedtest.Options{})
	var failure *schedtest.Failure
	if !errors.As(err, &failure) || len(failure.Shorter) != 6 {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(failure.Reproducer())})
	if !errors.Is(err, schedtest.Violation("lost hit")) {
		t.Fatal(err)
	}
}

func TestDistinguished(t *testing.T) {
	m := snapshot_Distinguished_machineSSA()
	if m.Canonical != nil || m.Representative != nil {
		t.Fatal("worker index distinguishes the actors")
	}
}
