package waitgroup

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
)

func TestLayoutBlocked(t *testing.T) {
	checkBlocked(t, snapshot_Blocked_machineSSA(), false, true)
}
func TestCompareBlocked(t *testing.T) {
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelReference}, {SharedMemory: true}, {Mode: schedtest.ModelCompare}} {
		m, err := schedtest.ManagedFixture(cfg, Blocked)
		if err != nil {
			t.Fatal(err)
		}
		checkBlocked(t, m, true, cfg.Mode == schedtest.ModelOptimized)
	}
}
func checkBlocked[S comparable](t *testing.T, m schedtest.Machine[S], model, merges bool) {
	t.Helper()
	for _, opts := range []schedtest.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: schedtest.ReductionEntry, Verify: true}, {Reduction: schedtest.ReductionPartialOrder, Verify: true}, {Reduction: schedtest.ReductionDynamicOrder, Verify: true}, {Reduction: schedtest.ReductionDPOR, Verify: true}} {
		if opts.Verify && !merges || opts.Compact && model {
			continue
		}
		_, err := m.Explore(opts)
		var f *schedtest.Failure
		if !errors.As(err, &f) || f.Cause != schedtest.Deadlock(0) || len(f.Path) != 1 {
			t.Fatal(opts, err)
		}
		if s := m.Resume(m.Initial, f.Path[0]); m.Terminal(s) != f.Cause {
			t.Fatal(opts, s)
		}
	}
}

func TestLayoutBlockedGroups(t *testing.T) {
	checkGroups(t, snapshot_BlockedGroups_machineSSA(), true)
}

func TestCompareBlockedGroups(t *testing.T) {
	for _, cfg := range []schedtest.ModelConfig{{}, {Mode: schedtest.ModelReference}, {Mode: schedtest.ModelCompare}, {SharedMemory: true}} {
		m, err := schedtest.ManagedFixture(cfg, BlockedGroups)
		if err != nil {
			t.Fatal(err)
		}
		checkGroups(t, m, cfg.Mode == schedtest.ModelOptimized)
	}
}

func checkGroups[S comparable](t *testing.T, m schedtest.Machine[S], merges bool) {
	t.Helper()
	for _, r := range []schedtest.Reduction{schedtest.ReductionNone, schedtest.ReductionEntry, schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
		if !merges && r != schedtest.ReductionNone {
			continue
		}
		_, err := m.Explore(schedtest.Options{Reduction: r, Verify: r != schedtest.ReductionNone})
		f, ok := errors.AsType[*schedtest.Failure](err)
		if !ok || f.Cause != schedtest.Deadlock(1) || len(f.WaitFor) != 3 {
			t.Fatal(r, err)
		}
		for i, edge := range f.WaitFor {
			want := "counter is 2"
			if i == 2 {
				want = "counter is 1"
			}
			if edge.Actor != i+1 || edge.AcquiredBy != -1 || edge.Reason != want {
				t.Fatal(r, edge)
			}
		}
		if a, b, c := f.WaitFor[0].Resource, f.WaitFor[1].Resource, f.WaitFor[2].Resource; a == "" || c == "" || a != b || a == c {
			t.Fatal(r, f.WaitFor)
		}
	}
}
