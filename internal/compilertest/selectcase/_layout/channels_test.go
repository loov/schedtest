package selectcase

import (
	"errors"
	"slices"
	"testing"

	"github.com/loov/schedtest"
)

func failureOptions() []schedtest.Options {
	return []schedtest.Options{
		{}, {Compact: true, Audit: true}, {Exhaustive: true},
		{Reduction: schedtest.ReductionPartialOrder, Verify: true},
		{Reduction: schedtest.ReductionDynamicOrder, Verify: true},
		{Reduction: schedtest.ReductionDPOR, Verify: true},
	}
}

func violationPath[S comparable](t *testing.T, m schedtest.Machine[S], opts schedtest.Options) []schedtest.Choice {
	t.Helper()
	_, err := m.Explore(opts)
	var failure *schedtest.Failure
	var violation schedtest.Violation
	if !errors.As(err, &failure) || !errors.As(failure.Cause, &violation) {
		t.Fatal(opts, err)
	}
	return failure.Path
}

func TestChannelReplay(t *testing.T) {
	m := snapshot_Snapshot_machineSSA()
	// Recording only a channel transfer would omit the shared write
	// and the invariant read that explain this failure.
	if m.History != nil {
		t.Fatal("partial history for a select with shared state")
	}
	for _, opts := range failureOptions() {
		path := violationPath(t, m, opts)
		s := m.Initial
		for _, c := range path {
			s = m.Resume(s, c)
		}
		if s.Shared.X0 != 5 || s.Shared.X1 != 1 {
			t.Fatal(path, s)
		}
	}
	// Choosing case zero or parking the receiver first must pass.
	for _, schedule := range []string{"0,1,0,1", "1,0,1.1,0"} {
		if _, err := m.Explore(schedtest.Options{Schedule: schedule}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCompareChannelReplay(t *testing.T) {
	f := snapshot_Snapshot_machineSSA()
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		m, err := schedtest.ManagedFixture(cfg, Snapshot)
		if err != nil {
			t.Fatal(err)
		}
		for _, opts := range []schedtest.Options{{}, {Schedule: "0,1,0.1,1"}, {Schedule: "0,1,1.1"}} {
			model := violationPath(t, m, opts)
			fixed := violationPath(t, f, opts)
			if replay := violationPath(t, f, schedtest.Options{Schedule: schedtest.Schedule(model)}); !slices.Equal(model, replay) {
				t.Fatal(model, replay)
			}
			if replay := violationPath(t, m, schedtest.Options{Schedule: schedtest.Schedule(fixed)}); !slices.Equal(fixed, replay) {
				t.Fatal(fixed, replay)
			}
		}
	}
}

func TestBlockedSend(t *testing.T) {
	m := snapshot_Stuck_machineSSA()
	for _, opts := range failureOptions() {
		_, err := m.Explore(opts)
		var f *schedtest.Failure
		if !errors.As(err, &f) || f.Cause != schedtest.Deadlock(0) || len(f.Path) != 2 {
			t.Fatal(opts, err)
		}
		if len(f.WaitFor) != 1 || f.WaitFor[0].Actor != 0 || f.WaitFor[0].Reason != "buffer holds 1 of 1 values" {
			t.Fatal(opts, f.WaitFor)
		}
		s := m.Initial
		for _, c := range f.Path {
			s = m.Resume(s, c)
		}
		if s.Channels.Ch0.N != 1 || s.Channels.Ch0.Data[0] != 1 || m.Terminal(s) != schedtest.Deadlock(0) {
			t.Fatal(s)
		}
	}
}

func unwound[S comparable](t *testing.T, m schedtest.Machine[S], opts schedtest.Options) *schedtest.Failure {
	t.Helper()
	_, err := m.Explore(opts)
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.Path) != 3 {
		t.Fatal(opts, err)
	}
	if _, ok := errors.AsType[schedtest.ModelPanic](f.Cause); !ok {
		t.Fatal(opts, err)
	}
	return f
}

func TestDeferredPanic(t *testing.T) {
	m := snapshot_DeferredPanic_machineSSA()
	for _, opts := range failureOptions() {
		f := unwound(t, m, opts)
		s := m.Initial
		for i, c := range f.Path {
			s = m.Resume(s, c)
			if s.Channels.Ch0.Closed != (i == 2) || i > 0 && (s.Channels.Ch0.N != 1 || s.Channels.Ch0.Data[0] != 42) {
				t.Fatal(i, s)
			}
		}
		if m.Check(s) != f.Cause {
			t.Fatal(f, s)
		}
	}
}

func TestCompareDeferredPanic(t *testing.T) {
	m := snapshot_DeferredPanic_machineSSA()
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelCompare}} {
		ref, err := schedtest.ManagedFixture(cfg, DeferredPanic)
		if err != nil {
			t.Fatal(err)
		}
		a := unwound(t, ref, schedtest.Options{})
		b := unwound(t, m, schedtest.Options{Schedule: schedtest.Schedule(a.Path)})
		c := unwound(t, ref, schedtest.Options{Schedule: schedtest.Schedule(b.Path)})
		if a.Cause != b.Cause || c.Cause != b.Cause || !slices.Equal(a.Path, b.Path) || !slices.Equal(c.Path, b.Path) {
			t.Fatal(a, b, c)
		}
	}
}
