package waitgroup

import (
	"errors"
	"testing"

	st "github.com/loov/schedtest"
)

func checkCompiled(t *testing.T) {
	checkBlocked(t, machineSSA(), false, true)
}
func checkCompare(t *testing.T) {
	for _, cfg := range []st.ModelConfig{{}, {Mode: st.ModelReference}, {SharedMemory: true}, {Mode: st.ModelCompare}} {
		m, err := modelSSA(cfg)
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
