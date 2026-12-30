//go:build schedtest_ssa

package fixturetest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

type Replay[S comparable] struct {
	Machine[S]
	fixtureargs.Replay
}

func escaped[S comparable](invariant bool, t *testing.T, m st.Machine[S], opts st.Options) *st.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	var f *st.Failure
	var cause any = new(st.ModelPanic)
	if invariant {
		cause = new(st.Violation)
	}
	if !errors.As(err, &f) || !errors.As(f.Cause, cause) {
		t.Fatal(opts, err)
	}
	return f
}

func (c Replay[S]) Check(t *testing.T) {
	m := c.Snapshot()
	options := []st.Options{{}, {Symmetry: true}, {Symmetry: true, Compact: true, Audit: true}}
	if m.Actors <= 3 {
		options = append(options, st.Options{Symmetry: true, Verify: true}, st.Options{Symmetry: true, Workers: 2}, st.Options{Exhaustive: true})
		for _, r := range []st.Reduction{st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
			options = append(options, st.Options{Reduction: r, Verify: true})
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
	if m.Actors == 2 && !c.Invariant {
		if _, err := m.Explore(st.Options{Schedule: "0,1,0,1"}); err != nil {
			t.Fatal(err)
		}
	}
}

func (c Replay[S]) Compare(t *testing.T) {
	f := c.Snapshot()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := c.Managed(cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range c.Passing {
			want, err := m.Explore(st.Options{Schedule: schedule})
			if err != nil || !want.Replayed {
				t.Fatal(schedule, want, err)
			}
			got, err := f.Explore(st.Options{Schedule: schedule})
			if err != nil || got != want {
				t.Fatal(schedule, got, want, err)
			}
		}
		for _, schedule := range c.Schedules {
			a := escaped(c.Invariant, t, m, st.Options{Schedule: schedule})
			b := escaped(c.Invariant, t, f, st.Options{Schedule: st.Schedule(a.Path)})
			c := escaped(c.Invariant, t, m, st.Options{Schedule: st.Schedule(b.Path)})
			if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
				t.Fatalf("%s: %#v %#v %#v", schedule, a, b, c)
			}
		}
	}
}
