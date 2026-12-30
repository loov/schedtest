package waitgroup

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func TestLayoutBlocked(t *testing.T) {
	checkBlocked(t, snapshot_Blocked_machineSSA(), false, true)
}
func TestCompareBlocked(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}, {SharedMemory: true}, {Mode: st.ModelCompare}} {
		m, err := st.ManagedFixture(cfg, Blocked)
		if err != nil {
			t.Fatal(err)
		}
		checkBlocked(t, m, true, cfg.Mode == st.ModelOptimized)
	}
}
func checkBlocked[S comparable](t *testing.T, m st.Machine[S], model, merges bool) {
	t.Helper()
	for _, opts := range []st.Options{{}, {Compact: true, Audit: true}, {Exhaustive: true}, {Reduction: st.ReductionEntry, Verify: true}, {Reduction: st.ReductionPartialOrder, Verify: true}, {Reduction: st.ReductionDynamicOrder, Verify: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
		if opts.Verify && !merges || opts.Compact && model {
			continue
		}
		_, err := m.Explore(opts)
		var f *st.Failure
		if !errors.As(err, &f) || f.Cause != st.Deadlock(0) || len(f.Path) != 1 {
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
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		m, err := st.ManagedFixture(cfg, BlockedGroups)
		if err != nil {
			t.Fatal(err)
		}
		checkGroups(t, m, cfg.Mode == st.ModelOptimized)
	}
}

func checkGroups[S comparable](t *testing.T, m st.Machine[S], merges bool) {
	t.Helper()
	for _, r := range []st.Reduction{st.ReductionNone, st.ReductionEntry, st.ReductionPartialOrder, st.ReductionDynamicOrder, st.ReductionDPOR} {
		if !merges && r != st.ReductionNone {
			continue
		}
		_, err := m.Explore(st.Options{Reduction: r, Verify: r != st.ReductionNone})
		f, ok := errors.AsType[*st.Failure](err)
		if !ok || f.Cause != st.Deadlock(1) || len(f.WaitFor) != 3 {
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
