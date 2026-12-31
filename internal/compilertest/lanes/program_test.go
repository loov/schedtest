package lanes

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestLaneShared(t *testing.T) {
	t.Run("Two", func(t *testing.T) { checkShared(t, Two) })
	t.Run("Callback", func(t *testing.T) { checkShared(t, Callback) })
	t.Run("Receive", func(t *testing.T) { checkShared(t, Receive) })
	t.Run("InferredFields", func(t *testing.T) { checkShared(t, InferredFields) })
	t.Run("PrivateLock", func(t *testing.T) { checkShared(t, PrivateLock) })
}

func checkShared(t *testing.T, setup func(*schedtest.Scenario)) {
	m, err := (schedtest.ModelConfig{SharedMemory: true}).Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
		got, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
		if err != nil || !got.Complete {
			t.Fatal(r, got, err)
		}
	}
	got, err := m.Explore(schedtest.Options{Symmetry: true, Verify: true})
	if err != nil || !got.Complete || got.SymmetryDropped != "" {
		t.Fatal(got, err)
	}
}

func TestCaseLaneCallback(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(Callback)
		if err != nil {
			t.Fatal(err)
		}
		if m.Canonical == nil || m.Representative == nil ||
			!m.Representative(m.Initial, 0) || m.Representative(m.Initial, 1) {
			t.Fatal("expected interchangeable workers at entry")
		}
		// Once just one worker advances, either worker can run.
		step := func(id int) schedtest.ModelState {
			label, _ := m.Offer(m.Initial, id)
			return m.Resume(m.Initial, schedtest.Choice{Actor: id, Label: label})
		}
		left, right := step(0), step(1)
		if left == right || m.Canonical(left) != m.Canonical(right) ||
			!m.Representative(left, 1) || !m.Representative(right, 1) {
			t.Fatal("incorrect worker partition after entry")
		}
		got, err := m.Explore(schedtest.Options{Symmetry: true, Compact: true, Audit: true})
		if err != nil || !got.Complete || got.States != 20 || got.Steps != 30 || got.SymmetryDropped != "" {
			t.Fatal(got, err)
		}
		got, err = m.Explore(schedtest.Options{Exhaustive: true})
		if err != nil || !got.Complete || got.Runs != 80 {
			t.Fatal(got, err)
		}
	})
}

func TestLaneCallbackRestrictions(t *testing.T) {
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelReference}} {
		// Inference in the managed model requires a direct index.
		// The typed compiler can follow this concrete callback.
		inferred, err := cfg.Compile(InferredCallback)
		if cfg.Mode == schedtest.ModelOptimized {
			if err == nil {
				t.Fatal("managed inference accepted an indirect index")
			}
		} else {
			if err != nil {
				t.Fatal(err)
			}
			if got, err := inferred.Explore(schedtest.Options{Exhaustive: true}); err != nil || !got.Complete || got.Runs != 2 {
				t.Fatal(got, err)
			}
		}
		m, err := cfg.Compile(SliceOpen)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := m.Explore(schedtest.Options{}); err != nil || !got.Complete {
			t.Fatal(got, err)
		}
		if _, err := m.Explore(schedtest.Options{Symmetry: true}); err == nil {
			t.Fatal("accepted a slice with worker-dependent capacity")
		}
	}
}

func TestCaseLaneTransfer(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		// Swapping parked receivers permutes the sender's variants.
		// The first worker is actor 1 for Rendezvous. In Select each
		// worker offers two cases on the same channel.
		a, err := schedtest.Compile(Rendezvous)
		if err != nil {
			t.Fatal(err)
		}
		b, err := schedtest.Compile(Select)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range []schedtest.Compiled{a, b} {
			for _, edited := range []bool{false, true} {
				if edited {
					m.Check = func(schedtest.ModelState) error { return nil }
				}
				got, err := m.Explore(schedtest.Options{Symmetry: true, Verify: true, Compact: !edited, Audit: !edited})
				if err != nil || !got.Complete || got.SymmetryDropped != "" {
					t.Fatal(edited, got, err)
				}
			}
		}
	})
}
