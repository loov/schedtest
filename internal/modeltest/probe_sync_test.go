//go:build schedtest_ssa

package modeltest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func litmusViolation(t *testing.T, m explorable, opts schedtest.Options) *schedtest.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok {
		t.Fatal(opts, err)
	}
	if _, ok := errors.AsType[schedtest.Violation](f.Cause); !ok {
		t.Fatal(opts, err)
	}
	return f
}

func probeLitmus[S comparable](pair fixturetest.Machine[S], fail, pass string) probeChecks {
	check := func(t *testing.T) {
		m := pair.Snapshot()
		for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
			litmusViolation(t, m, opts)
		}
		litmusViolation(t, m, schedtest.Options{Schedule: fail})
		if _, err := m.Explore(schedtest.Options{Schedule: pass}); err != nil {
			t.Fatal(err)
		}
	}

	compare := func(t *testing.T) {
		m := pair.Snapshot()
		for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}, {SharedMemory: true}} {
			ref, err := pair.Managed(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.SharedMemory {
				// Shared reads and writes add steps to the replay.
				for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
					litmusViolation(t, ref, schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
				}
				continue
			}
			for _, f := range []*schedtest.Failure{litmusViolation(t, m, schedtest.Options{}), litmusViolation(t, ref, schedtest.Options{})} {
				for _, path := range [][]schedtest.Choice{f.Path, f.Reproducer()} {
					opts := schedtest.Options{Schedule: schedtest.Schedule(path)}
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
		for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}} {
			opts.MaxSteps = 200
			got, err := m.Explore(opts)
			if err != nil || !got.Complete || got.States > 20 {
				t.Fatal(opts, got, err)
			}
		}
	}

	compare := func(t *testing.T) {
		f := pair.Snapshot()
		m, err := pair.Managed(schedtest.ModelConfig{})
		if err != nil {
			t.Fatal(err)
		}
		mapped := map[schedtest.ModelState]S{}
		reverse := map[S]schedtest.ModelState{}
		var visit func(schedtest.ModelState, S)
		visit = func(a schedtest.ModelState, b S) {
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
					visit(m.Resume(a, schedtest.Choice{Actor: id, Label: l}), f.Resume(b, schedtest.Choice{Actor: id, Label: label}))
				}
			}
		}
		visit(m.Initial, f.Initial)
	}
	return probeChecks{check, compare}
}
