package selectcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
)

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

func checkCompiled(t *testing.T) {
	m := machineSSA()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		f := escaped(t, m, opts)
		s := m.Initial
		for _, c := range f.Path {
			s = m.Resume(s, c)
		}
		if m.Check(s) != f.Cause {
			t.Fatal(f, s)
		}
		if m.Actors == 1 && any(s.W0) != false {
			t.Fatal("deferred unlock did not run", s)
		}
	}
	if m.Actors == 1 {
		if _, err := m.Explore(st.Options{Schedule: "0,0,0"}); err != nil {
			t.Fatal(err)
		}
	}
}

func checkCompare(t *testing.T) {
	f := machineSSA()
	schedules := []string{"0,1,0,1", "1,0,1"}
	if f.Actors == 1 {
		schedules = []string{"0,0.1,0", "0,0.2,0", "0,0.3,0", "0,0.4,0", "0,0.5,0,0", "0,0.6,0"}
	}
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		m, err := cfg.Compile(setupSSA)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range schedules {
			a := escaped(t, m, st.Options{Schedule: schedule})
			b := escaped(t, f, st.Options{Schedule: st.Schedule(a.Path)})
			c := escaped(t, m, st.Options{Schedule: st.Schedule(b.Path)})
			if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
				t.Fatalf("%s: %#v %#v %#v", schedule, a, b, c)
			}
		}
	}
}
