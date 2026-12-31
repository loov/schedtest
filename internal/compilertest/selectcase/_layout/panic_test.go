package selectcase

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func escaped[S comparable](t *testing.T, m schedtest.Machine[S], opts schedtest.Options) *schedtest.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	var f *schedtest.Failure
	var p schedtest.ModelPanic
	if !errors.As(err, &f) || !errors.As(f.Cause, &p) {
		t.Fatal(opts, err)
	}
	return f
}

func TestPanicPayloads(t *testing.T) {
	t.Run("UserPanic", func(t *testing.T) {
		checkPanic(t, UserPanic, snapshot_UserPanic_machineSSA(), nil)
	})
	t.Run("ScalarPanic", func(t *testing.T) {
		checkPanic(t, ScalarPanic, snapshot_ScalarPanic_machineSSA(), func(s snapshot_ScalarPanic_worldSSA) bool { return s.Shared.X0 })
	})
	t.Run("HelperPanic", func(t *testing.T) {
		checkPanic(t, HelperPanic, snapshot_HelperPanic_machineSSA(), func(s snapshot_HelperPanic_worldSSA) bool { return s.Shared.X0 })
	})
	t.Run("ClosurePanic", func(t *testing.T) {
		checkPanic(t, ClosurePanic, snapshot_ClosurePanic_machineSSA(), func(s snapshot_ClosurePanic_worldSSA) bool { return s.Shared.X0 })
	})
	t.Run("PanicOnly", func(t *testing.T) {
		checkPanic(t, PanicOnly, snapshot_PanicOnly_machineSSA(), func(s snapshot_PanicOnly_worldSSA) bool { return s.Shared.X0 })
	})
}

func checkPanic[S comparable](t *testing.T, setup fixturetest.Setup, m schedtest.Machine[S], held func(S) bool) {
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
		if _, err := m.Explore(schedtest.Options{Schedule: "0,0,0"}); err != nil {
			t.Fatal(err)
		}
		schedules = []string{"0,0.1,0", "0,0.2,0", "0,0.3,0", "0,0.4,0", "0,0.5,0,0", "0,0.6,0"}
	}
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		ref, err := schedtest.ManagedFixture(cfg, setup)
		if err != nil {
			t.Fatal(err)
		}
		for _, schedule := range schedules {
			a := escaped(t, ref, schedtest.Options{Schedule: schedule})
			b := escaped(t, m, schedtest.Options{Schedule: schedtest.Schedule(a.Path)})
			c := escaped(t, ref, schedtest.Options{Schedule: schedtest.Schedule(b.Path)})
			if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
				t.Fatalf("%s: %#v %#v %#v", schedule, a, b, c)
			}
		}
	}
}

func TestDivideDefer(t *testing.T) {
	fixturetest.CheckFault(t, DivideDefer, snapshot_DivideDefer_machineSSA, 0, func(s snapshot_DivideDefer_worldSSA) bool { return s.Shared.X0 })
}

func TestExpectPanic(t *testing.T) {
	t.Run("ExpectActor", func(t *testing.T) {
		fixturetest.CheckFault(t, ExpectActor, snapshot_ExpectActor_machineSSA, 0, nil)
	})
	t.Run("ExpectHelper", func(t *testing.T) {
		fixturetest.CheckFault(t, ExpectHelper, snapshot_ExpectHelper_machineSSA, 1, nil)
	})
	t.Run("ExpectAfterRecovery", func(t *testing.T) {
		fixturetest.CheckFault(t, ExpectAfterRecovery, snapshot_ExpectAfterRecovery_machineSSA, 1, nil)
	})
	t.Run("UnexpectedPanic", func(t *testing.T) {
		fixturetest.CheckFault(t, UnexpectedPanic, snapshot_UnexpectedPanic_machineSSA, 1, nil)
	})
	t.Run("UnexpectedAfterRecovery", func(t *testing.T) {
		fixturetest.CheckFault(t, UnexpectedAfterRecovery, snapshot_UnexpectedAfterRecovery_machineSSA, 0, nil)
	})
}
