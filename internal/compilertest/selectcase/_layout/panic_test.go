package selectcase

import (
	"errors"
	"slices"
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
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

func TestPanicPayloads(t *testing.T) {
	t.Run("UserPanic", func(t *testing.T) {
		checkPanic(t, UserPanic, fixed_UserPanic_machineSSA(), nil)
	})
	t.Run("ScalarPanic", func(t *testing.T) {
		checkPanic(t, ScalarPanic, fixed_ScalarPanic_machineSSA(), func(s fixed_ScalarPanic_worldSSA) bool { return s.W0 })
	})
	t.Run("HelperPanic", func(t *testing.T) {
		checkPanic(t, HelperPanic, fixed_HelperPanic_machineSSA(), func(s fixed_HelperPanic_worldSSA) bool { return s.W0 })
	})
	t.Run("ClosurePanic", func(t *testing.T) {
		checkPanic(t, ClosurePanic, fixed_ClosurePanic_machineSSA(), func(s fixed_ClosurePanic_worldSSA) bool { return s.W0 })
	})
	t.Run("PanicOnly", func(t *testing.T) {
		checkPanic(t, PanicOnly, fixed_PanicOnly_machineSSA(), func(s fixed_PanicOnly_worldSSA) bool { return s.W0 })
	})
}

func checkPanic[S comparable](t *testing.T, setup fixturetest.Setup, m st.Machine[S], held func(S) bool) {
	t.Helper()
	for _, opts := range failureOptions() {
		f := escaped(t, m, opts)
		s := m.Initial
		for _, c := range f.Path {
			s = m.Resume(s, c)
		}
		if m.Check(s) != f.Cause {
			t.Fatal(f, s)
		}
		if held != nil && held(s) {
			t.Fatal("deferred unlock did not run", s)
		}
	}
	schedules := []string{"0,1,0,1", "1,0,1"}
	if m.Actors == 1 {
		if held == nil {
			t.Fatal("missing probe for deferred unlock")
		}
		if _, err := m.Explore(st.Options{Schedule: "0,0,0"}); err != nil {
			t.Fatal(err)
		}
		schedules = []string{"0,0.1,0", "0,0.2,0", "0,0.3,0", "0,0.4,0", "0,0.5,0,0", "0,0.6,0"}
	}
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelCompare}} {
		ref, err := st.ManagedFixture(cfg, setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range schedules {
			a := escaped(t, ref, st.Options{Schedule: schedule})
			b := escaped(t, m, st.Options{Schedule: st.Schedule(a.Path)})
			c := escaped(t, ref, st.Options{Schedule: st.Schedule(b.Path)})
			if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
				t.Fatalf("%s: %#v %#v %#v", schedule, a, b, c)
			}
		}
	}
}

func TestDivideDefer(t *testing.T) {
	checkFault(t, DivideDefer, fixed_DivideDefer_machineSSA, 0, func(s fixed_DivideDefer_worldSSA) bool { return s.W0 })
}

func TestExpectPanic(t *testing.T) {
	t.Run("ExpectActor", func(t *testing.T) {
		checkFault(t, ExpectActor, fixed_ExpectActor_machineSSA, 0, nil)
	})
	t.Run("ExpectHelper", func(t *testing.T) {
		checkFault(t, ExpectHelper, fixed_ExpectHelper_machineSSA, 1, nil)
	})
	t.Run("ExpectAfterRecovery", func(t *testing.T) {
		checkFault(t, ExpectAfterRecovery, fixed_ExpectAfterRecovery_machineSSA, 1, nil)
	})
	t.Run("UnexpectedPanic", func(t *testing.T) {
		checkFault(t, UnexpectedPanic, fixed_UnexpectedPanic_machineSSA, 1, nil)
	})
	t.Run("UnexpectedAfterRecovery", func(t *testing.T) {
		checkFault(t, UnexpectedAfterRecovery, fixed_UnexpectedAfterRecovery_machineSSA, 0, nil)
	})
}

func checkFault[S comparable](t *testing.T, setup fixturetest.Setup, fixed func() st.Machine[S], bad int, held func(S) bool) {
	t.Helper()
	m := fixturetest.Machine[S]{
		Fixed: fixed,
		Model: func(cfg st.ModelConfig) (st.Machine[st.ModelState], error) {
			return st.ManagedFixture(cfg, setup)
		},
	}
	c := m.Fault(bad, held)
	t.Run("compiled", c.Check)
	t.Run("compare", c.Compare)
}
