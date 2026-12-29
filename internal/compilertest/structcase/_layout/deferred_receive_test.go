package structcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func TestDeferredReceivePanic(t *testing.T) {
	t.Run("inline", func(t *testing.T) { checkDeferredReceivePanic(t, fixed_DeferredReceivePanic_machineSSA) })
	t.Run("frame", func(t *testing.T) { checkDeferredReceivePanic(t, frame_DeferredReceivePanic_machineSSA) })
}

func checkDeferredReceivePanic[S comparable](t *testing.T, fixed func() st.Machine[S]) {
	t.Helper()
	t.Run("compiled", func(t *testing.T) {
		m := fixed()
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
			_, err := m.Explore(opts)
			if _, ok := errors.AsType[st.ModelPanic](err); !ok {
				t.Fatal("missed panic after receive", opts, err)
			}
		}
	})

	// Explore all ways to park the sender or receiver first. In particular
	// the panic must stay pending through the handoff and the final Step.
	t.Run("compare", func(t *testing.T) {
		f := fixed()
		for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
			m, err := st.ManagedFixture(cfg, DeferredReceivePanic)
			if err != nil {
				t.Fatal(err)
			}
			leaves := 0
			var visit func(st.ModelState, S, []st.Choice)
			visit = func(a st.ModelState, b S, path []st.Choice) {
				if m.Check(a) != f.Check(b) {
					t.Fatal(path, m.Check(a), f.Check(b))
				}
				if fault := m.Check(a); fault != nil {
					if path[len(path)-1].Label != "last" {
						t.Fatal("early panic", path)
					}
					_, err := f.Explore(st.Options{Schedule: st.Schedule(path)})
					failure, ok := errors.AsType[*st.Failure](err)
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
						c := st.Choice{Actor: id, Label: label, Variant: variant}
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
