package structcase

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

func TestDeferredReceivePanic(t *testing.T) {
	checkDeferredReceivePanic(t, snapshot_DeferredReceivePanic_machineSSA)
}

func checkDeferredReceivePanic[S comparable](t *testing.T, fixed func() schedtest.Machine[S]) {
	t.Helper()
	t.Run("compiled", func(t *testing.T) {
		m := fixed()
		for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
			_, err := m.Explore(opts)
			if _, ok := errors.AsType[schedtest.ModelPanic](err); !ok {
				t.Fatal("missed panic after receive", opts, err)
			}
		}
	})

	// Explore all ways to park the sender or receiver first. In particular
	// the panic must stay pending through the handoff and the final Step.
	t.Run("compare", func(t *testing.T) {
		f := fixed()
		for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
			m, err := schedtest.ManagedFixture(cfg, DeferredReceivePanic)
			if err != nil {
				t.Fatal(err)
			}
			leaves := 0
			var visit func(schedtest.ModelState, S, []schedtest.Choice)
			visit = func(a schedtest.ModelState, b S, path []schedtest.Choice) {
				if m.Check(a) != f.Check(b) {
					t.Fatal(path, m.Check(a), f.Check(b))
				}
				if fault := m.Check(a); fault != nil {
					if path[len(path)-1].Label != "last" {
						t.Fatal("early panic", path)
					}
					_, err := f.Explore(schedtest.Options{Schedule: schedtest.Schedule(path)})
					failure, ok := errors.AsType[*schedtest.Failure](err)
					if !ok || failure.Cause != fault || !slices.Equal(failure.Path, path) {
						t.Fatal(path, fault, err)
					}
					leaves++
					return
				}
				for id := range m.Actors {
					label, n := m.Offer(a, id)
					got, count := f.Offer(b, id)
					if count != n || n != 0 && label != got {
						t.Fatal(path, id, label, n, got, count)
					}
					for variant := range n {
						c := schedtest.Choice{Actor: id, Label: label, Variant: variant}
						next := f.Resume(b, c)
						if next != f.Resume(b, c) {
							t.Fatal("unstable handoff", path, c)
						}
						visit(m.Resume(a, c), next, append(path, c))
					}
				}
			}
			visit(m.Initial, f.Initial, nil)
			if leaves != 18 {
				t.Fatal("paths", leaves)
			}
		}
	})
}
