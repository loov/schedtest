package waitgroup

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	checkGroups(t, machineSSA(), true)
}

func checkCompare(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}, {Mode: st.ModelCompare}, {SharedMemory: true}} {
		m, err := modelSSA(cfg)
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
