//go:build schedtest_ssa

package modeltest

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/loov/schedtest/machine"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func probeProjection[S comparable](pair fixturetest.Machine[S]) probeChecks {
	check := func(t *testing.T) {
		f := pair.Snapshot()
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
			_, err := f.Explore(opts)
			if _, ok := errors.AsType[st.ModelPanic](err); !ok {
				t.Fatal(opts, err)
			}
		}
	}

	compare := func(t *testing.T) {
		f := pair.Snapshot()
		for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
			m, err := pair.Managed(cfg)
			if err != nil {
				t.Fatal(err)
			}
			for variant := range 2 {
				a, b := m.Initial, f.Initial
				var path []st.Choice
				for range 4 {
					label, n := m.Offer(a, 0)
					l, k := f.Offer(b, 0)
					if k != n || n != 0 && label != l {
						t.Fatal(path, label, n, l, k)
					}
					if n == 0 {
						break
					}
					c := st.Choice{Label: l}
					if k == 2 {
						c.Variant = variant
					}
					path = append(path, c)
					a, b = m.Resume(a, c), f.Resume(b, c)
					if m.Check(a) != f.Check(b) {
						t.Fatal(path, m.Check(a), f.Check(b))
					}
				}
				if variant == 0 {
					if _, k := f.Offer(b, 0); k != 0 || f.Check(b) != nil {
						t.Fatal(path, b)
					}
					continue
				}
				for _, run := range []func(st.Options) (st.Stats, error){m.Explore, f.Explore} {
					_, err := run(st.Options{Schedule: st.Schedule(path)})
					var failure *st.Failure
					if !errors.As(err, &failure) || failure.Cause != f.Check(b) || !slices.Equal(failure.Path, path) {
						t.Fatal(path, err)
					}
				}
			}
		}
	}
	return probeChecks{check, compare}
}

func probeSharedMemory[S comparable](pair fixturetest.Machine[S]) probeChecks {
	// The production binder gets shared-memory history from the managed
	// replay. This probe calls the factory without the package binding.
	machine := func(t *testing.T) machine.Machine[S] {
		t.Helper()
		f := pair.Snapshot()
		model, err := pair.Managed(st.ModelConfig{SharedMemory: true})
		if err != nil {
			t.Fatal(err)
		}
		f.History = model.History
		return f
	}
	check := func(t *testing.T) {
		m := machine(t)
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionEntry, Verify: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
			_, err := m.Explore(opts)
			f, ok := errors.AsType[*st.Failure](err)
			if !ok || !strings.Contains(f.Details, "overwritten at step") || len(f.CausalChain(len(f.Events))) == 0 {
				t.Fatal(opts, err)
			}
		}
	}

	// Check all interleavings against both model layouts. The second
	// writer can overwrite the first with the same value.
	compare := func(t *testing.T) {
		f := machine(t)
		for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference, st.ModelCompare} {
			m, err := pair.Managed(st.ModelConfig{SharedMemory: true, Mode: mode})
			if err != nil {
				t.Fatal(err)
			}
			// The scalar store ends with Done. The waiter must depend
			// on that step even before its next step reads the count.
			opts := st.Options{Schedule: "0,1,2,0,1,0,1,2,2"}
			_, modelErr := m.Explore(opts)
			_, compiledErr := f.Explore(opts)
			want, wok := errors.AsType[*st.Failure](modelErr)
			got, gok := errors.AsType[*st.Failure](compiledErr)
			if !wok || !gok || len(got.Events) != 9 || len(want.Events) != 9 {
				t.Fatal(mode, modelErr, compiledErr)
			}
			for i, event := range want.Events {
				if !slices.Equal(event.Causes, got.Events[i].Causes) {
					t.Fatal(mode, i+1, event.Causes, got.Events[i].Causes)
				}
			}
			var passes, faults int
			var walk func(st.ModelState, S, []st.Choice)
			walk = func(a st.ModelState, b S, path []st.Choice) {
				if want, got := m.Check(a), f.Check(b); want != got {
					t.Fatal(mode, path, want, got)
				}
				if f.Check(b) != nil {
					faults++
					return
				}
				leaf := true
				for i := range m.Actors {
					l, n := m.Offer(a, i)
					label, count := f.Offer(b, i)
					want := l
					if m.Unstarted(a, i) {
						want = st.EntryLabel(m, a, i)
					}
					if count != n || n != 0 && label != want {
						t.Fatal(mode, path, i, l, n, label, count)
					}
					for v := range n {
						leaf = false
						c := st.Choice{Actor: i, Label: l, Variant: v}
						after := m.Resume(a, c)
						c.Label = label
						walk(after, f.Resume(b, c), append(path, c))
					}
				}
				if leaf {
					passes++
				}
			}
			walk(m.Initial, f.Initial, nil)
			if passes != 56 || faults != 84 {
				t.Fatal(mode, passes, faults)
			}
		}
	}
	return probeChecks{check, compare}
}
