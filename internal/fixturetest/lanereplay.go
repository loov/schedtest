//go:build schedtest_ssa

package fixturetest

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

type Replay[S comparable] struct {
	Fixed              func() st.Machine[S]
	Model              func(st.ModelConfig) (st.Machine[st.ModelState], error)
	Passing, Schedules []string
}

func escaped[S comparable](t *testing.T, m st.Machine[S], opts st.Options) *st.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	var f *st.Failure
	var p st.ModelPanic
	if !errors.As(err, &f) || !errors.As(f.Cause, &p) {
		t.Fatal(opts, err)
	}
	return f
}

func (c Replay[S]) Check(t *testing.T) {
	m := c.Fixed()
	options := []st.Options{{}, {Symmetry: true}, {Symmetry: true, Compact: true, Audit: true}}
	if m.Actors <= 3 {
		options = append(options, st.Options{Symmetry: true, Verify: true}, st.Options{Symmetry: true, Workers: 2}, st.Options{Exhaustive: true})
		for _, r := range []st.Reduction{st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
			options = append(options, st.Options{Reduction: r, Verify: true})
		}
	}
	for _, opts := range options {
		f := escaped(t, m, opts)
		s := m.Initial
		for _, c := range f.Path {
			s = m.Resume(s, c)
		}
		if m.Check(s) != f.Cause {
			t.Fatal(f, s)
		}
	}
	if m.Actors == 2 {
		if _, err := m.Explore(st.Options{Schedule: "0,1,0,1"}); err != nil {
			t.Fatal(err)
		}
	}
}

func (c Replay[S]) Compare(t *testing.T) {
	f := c.Fixed()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := c.Model(cfg)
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
			a := escaped(t, m, st.Options{Schedule: schedule})
			b := escaped(t, f, st.Options{Schedule: st.Schedule(a.Path)})
			c := escaped(t, m, st.Options{Schedule: st.Schedule(b.Path)})
			if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
				t.Fatalf("%s: %#v %#v %#v", schedule, a, b, c)
			}
		}
	}
}
