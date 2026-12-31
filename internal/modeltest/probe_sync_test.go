//go:build schedtest_ssa

package modeltest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest/machine"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func litmusViolation[S comparable](t *testing.T, m machine.Machine[S], opts st.Options) *st.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	if !ok {
		t.Fatal(opts, err)
	}
	if _, ok := errors.AsType[st.Violation](f.Cause); !ok {
		t.Fatal(opts, err)
	}
	return f
}

func probeLitmus[S comparable](pair fixturetest.Machine[S], fail, pass string) probeChecks {
	check := func(t *testing.T) {
		m := pair.Snapshot()
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
			litmusViolation(t, m, opts)
		}
		litmusViolation(t, m, st.Options{Schedule: fail})
		if _, err := m.Explore(st.Options{Schedule: pass}); err != nil {
			t.Fatal(err)
		}
	}

	compare := func(t *testing.T) {
		m := pair.Snapshot()
		for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
			ref, err := pair.Managed(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.SharedMemory {
				// Shared reads and writes add steps to the replay.
				for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
					litmusViolation(t, ref, st.Options{Reduction: r, Verify: r != st.ReductionNone})
				}
				continue
			}
			for _, f := range []*st.Failure{litmusViolation(t, m, st.Options{}), litmusViolation(t, ref, st.Options{})} {
				for _, path := range [][]st.Choice{f.Path, f.Reproducer()} {
					opts := st.Options{Schedule: st.Schedule(path)}
					a := litmusViolation(t, m, opts)
					b := litmusViolation(t, ref, opts)
					if a.Cause != b.Cause || !slices.Equal(path, a.Path) || !slices.Equal(path, b.Path) {
						t.Fatal(cfg, path, a, b)
					}
				}
			}
		}
	}
	return probeChecks{check, compare}
}

func probeLockLoop[S comparable](pair fixturetest.Machine[S]) probeChecks {
	check := func(t *testing.T) {
		m := pair.Snapshot()
		// Verify requires an acyclic state graph. The finite paired
		// fixture exercises all reductions with and without memory gates.
		for _, opts := range []st.Options{{}, {Compact: true, Audit: true}} {
			opts.MaxSteps = 200
			got, err := m.Explore(opts)
			if err != nil || !got.Complete || got.States > 20 {
				t.Fatal(opts, got, err)
			}
		}
	}

	compare := func(t *testing.T) {
		f := pair.Snapshot()
		m, err := pair.Managed(st.ModelConfig{})
		if err != nil {
			t.Fatal(err)
		}
		mapped := map[st.ModelState]S{}
		reverse := map[S]st.ModelState{}
		var visit func(st.ModelState, S)
		visit = func(a st.ModelState, b S) {
			other, found := mapped[a]
			back, known := reverse[b]
			if found || known {
				if !found || !known || other != b || back != a {
					t.Fatal("state merge", a, b)
				}
				return
			}
			mapped[a], reverse[b] = b, a
			if len(mapped) > 21 || m.Check(a) != nil || f.Check != nil && f.Check(b) != nil {
				t.Fatal(a, b)
			}
			for id := range m.Actors {
				l, n := m.Offer(a, id)
				label, k := f.Offer(b, id)
				if n != k || n > 1 || n > 0 && !m.Unstarted(a, id) && l != label {
					t.Fatal(id, l, n, label, k)
				}
				if n > 0 {
					visit(m.Resume(a, st.Choice{Actor: id, Label: l}), f.Resume(b, st.Choice{Actor: id, Label: label}))
				}
			}
		}
		visit(m.Initial, f.Initial)
	}
	return probeChecks{check, compare}
}
