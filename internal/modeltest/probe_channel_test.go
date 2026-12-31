//go:build schedtest_ssa

package modeltest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func channelFailures[S comparable](t *testing.T, firstFails bool, m schedtest.Machine[S]) [2]error {
	t.Helper()
	s := m.Resume(m.Initial, schedtest.Choice{})
	if _, n := m.Offer(s, 0); n != 2 {
		t.Fatal(n)
	}
	var failures [2]error
	for i := range failures {
		err := m.Check(m.Resume(s, schedtest.Choice{Variant: i}))
		if _, ok := errors.AsType[schedtest.ModelPanic](err); ok != (firstFails || i == 1) || !ok && err != nil {
			t.Fatal(i, err)
		}
		failures[i] = err
	}
	return failures
}

func probeInitialChannel[S comparable](pair fixturetest.Machine[S], firstFails bool) probeChecks {
	check := func(t *testing.T) {
		channelFailures(t, firstFails, pair.Snapshot())
	}

	compare := func(t *testing.T) {
		want := channelFailures(t, firstFails, pair.Snapshot())
		for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
			m, err := pair.Managed(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got := channelFailures(t, firstFails, schedtest.Machine[schedtest.ModelState](m)); got != want {
				t.Fatal(cfg, got, want)
			}
		}
	}
	return probeChecks{check, compare}
}

func probeChannelHistory[S comparable](fixed func(int) (schedtest.Machine[S], error)) func(*testing.T) {
	return func(t *testing.T) {
		for _, n := range []int{1, 2, 1} {
			m, err := fixed(n)
			if err != nil {
				t.Fatal(n, err)
			}
			_, err = m.Explore(schedtest.Options{Schedule: "0,0,1,2,2"})
			var f *schedtest.Failure
			var p schedtest.ModelPanic
			if !errors.As(err, &f) || !errors.As(f.Cause, &p) || len(f.Path) != 5 {
				t.Fatal(n, err)
			}
			if len(f.Events) != 5 || !slices.Equal(f.Events[4].Causes, []int{4}) || len(f.WaitFor) != 2-n {
				t.Fatal(n, f.Events, f.WaitFor)
			}
			if n == 1 {
				if edge := f.WaitFor[0]; edge.Actor != 1 || edge.Operation != "send" || edge.Reason != "buffer holds 1 of 1 values" {
					t.Fatal(edge)
				}
			}
			s := m.Initial
			for _, c := range f.Path[:3] {
				s = m.Resume(s, c)
			}
			if _, choices := m.Offer(s, 1); choices != n-1 {
				t.Fatal(n, choices)
			}
		}
	}
}

func condFailure(t *testing.T, m explorable, opts schedtest.Options) *schedtest.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok {
		t.Fatal(opts, err)
	}
	if opts.Schedule != "" && schedtest.Schedule(f.Path) != opts.Schedule {
		t.Fatal(opts, f.Path)
	}
	if _, ok := errors.AsType[schedtest.ModelPanic](f.Cause); !ok && f.Cause != schedtest.Deadlock(0) {
		t.Fatal(opts, err)
	}
	return f
}

func probeCondition[S comparable](pair fixturetest.Machine[S], blocked string, awake []string) probeChecks {
	check := func(t *testing.T) {
		m := pair.Snapshot()
		for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
			condFailure(t, m, opts)
		}
		if f := condFailure(t, m, schedtest.Options{Schedule: blocked}); f.Cause != schedtest.Deadlock(0) {
			t.Fatal(f)
		}
		for _, schedule := range awake {
			f := condFailure(t, m, schedtest.Options{Schedule: schedule})
			if _, ok := errors.AsType[schedtest.ModelPanic](f.Cause); !ok {
				t.Fatal(f)
			}
		}
	}

	compare := func(t *testing.T) {
		f := pair.Snapshot()
		for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}, {SharedMemory: true}} {
			m, err := pair.Managed(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.SharedMemory {
				// Ordinary reads and writes can add steps here.
				for _, r := range []schedtest.Reduction{schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
					condFailure(t, m, schedtest.Options{Reduction: r, Verify: true})
				}
				continue
			}
			for _, schedule := range append([]string{blocked}, awake...) {
				a := condFailure(t, m, schedtest.Options{Schedule: schedule})
				b := condFailure(t, f, schedtest.Options{Schedule: schedtest.Schedule(a.Path)})
				if a.Cause != b.Cause || !slices.Equal(a.Path, b.Path) {
					t.Fatal(cfg, schedule, a, b)
				}
				for _, path := range [][]schedtest.Choice{a.Reproducer(), b.Reproducer()} {
					opts := schedtest.Options{Schedule: schedtest.Schedule(path)}
					x := condFailure(t, m, opts)
					y := condFailure(t, f, opts)
					if x.Cause != y.Cause || !slices.Equal(x.Path, y.Path) {
						t.Fatal(cfg, path, x, y)
					}
				}
			}
		}
	}
	return probeChecks{check, compare}
}
