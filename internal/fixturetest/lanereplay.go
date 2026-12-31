//go:build schedtest_ssa

package fixturetest

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

type Replay[S comparable] struct {
	Machine[S]
	fixtureargs.Replay
}

func escaped(invariant bool, t *testing.T, m interface {
	Explore(schedtest.Options) (schedtest.Stats, error)
}, opts schedtest.Options) *schedtest.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	var f *schedtest.Failure
	var cause any = new(schedtest.ModelPanic)
	if invariant {
		cause = new(schedtest.Violation)
	}
	if !errors.As(err, &f) || !errors.As(f.Cause, cause) {
		t.Fatal(opts, err)
	}
	return f
}

func (c Replay[S]) Check(t *testing.T) {
	m := c.Snapshot()
	options := []schedtest.Options{{}, {Symmetry: true}, {Symmetry: true, Compact: true, Audit: true}}
	if m.Actors <= 3 {
		options = append(options, schedtest.Options{Symmetry: true, Verify: true}, schedtest.Options{Symmetry: true, Workers: 2}, schedtest.Options{Exhaustive: true})
		for _, r := range []schedtest.Reduction{schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			options = append(options, schedtest.Options{Reduction: r, Verify: true})
		}
	}
	for _, opts := range options {
		f := escaped(c.Invariant, t, m, opts)
		s := m.Initial
		for _, c := range f.Path {
			s = m.Resume(s, c)
		}
		if m.Check(s) != f.Cause {
			t.Fatal(f, s)
		}
	}
}

func (c Replay[S]) Compare(t *testing.T) {
	f := c.Snapshot()
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := c.Managed(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range c.Passing {
			want, err := m.Explore(schedtest.Options{Schedule: schedule})
			if err != nil || !want.Replayed {
				t.Fatal(schedule, want, err)
			}
			got, err := f.Explore(schedtest.Options{Schedule: schedule})
			if err != nil || got != want {
				t.Fatal(schedule, got, want, err)
			}
		}
		for _, schedule := range c.Schedules {
			a := escaped(c.Invariant, t, m, schedtest.Options{Schedule: schedule})
			b := escaped(c.Invariant, t, f, schedtest.Options{Schedule: schedtest.Schedule(a.Path)})
			c := escaped(c.Invariant, t, m, schedtest.Options{Schedule: schedtest.Schedule(b.Path)})
			if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
				t.Fatalf("%s: %#v %#v %#v", schedule, a, b, c)
			}
		}
	}
}
