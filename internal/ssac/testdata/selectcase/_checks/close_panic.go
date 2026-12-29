package selectcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

func unwound[S comparable](t *testing.T, m st.Machine[S], opts st.Options) *st.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*st.Failure](err)
	if !ok || len(f.Path) != 3 {
		t.Fatal(opts, err)
	}
	if _, ok := errors.AsType[st.ModelPanic](f.Cause); !ok {
		t.Fatal(opts, err)
	}
	return f
}

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		f := unwound(t, m, opts)
		s := m.Initial
		for i, c := range f.Path {
			s = m.Resume(s, c)
			if s.W0.Closed != (i == 2) || i > 0 && (s.W0.N != 1 || s.W0.Data[0] != 42) {
				t.Fatal(i, s)
			}
		}
		if m.Check(s) != f.Cause {
			t.Fatal(f, s)
		}
	}
}

func checkCompare(t *testing.T) {
	m := machineSSA()
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		ref, err := modelSSA(cfg)
		if err != nil {
			t.Fatal(err)
		}
		a := unwound(t, ref, st.Options{})
		b := unwound(t, m, st.Options{Schedule: st.Schedule(a.Path)})
		c := unwound(t, ref, st.Options{Schedule: st.Schedule(b.Path)})
		if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
			t.Fatal(a, b, c)
		}
	}
}
