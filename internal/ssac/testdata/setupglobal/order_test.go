package setupglobal

import (
	"testing"

	st "github.com/loov/schedtest"
)

func TestOperandOrderModels(t *testing.T) {
	for _, shared := range []bool{false, true} {
		for _, mode := range []st.ModelMode{st.ModelOptimized, st.ModelReference} {
			checkOperandOrder(t, st.ModelConfig{Mode: mode, SharedMemory: shared})
		}
	}
}

func TestOperandOrder(t *testing.T) {
	st.RunTest(t, func(t *testing.T) { checkOperandOrder(t, st.ModelConfig{}) })
}

func checkOperandOrder(t *testing.T, cfg st.ModelConfig) {
	t.Helper()
	for _, tc := range []struct {
		name             string
		setup            func(*st.Scenario)
		runs, sharedRuns int
	}{
		{"Delayed", Delayed, 5, 36},
		{"Saved", Saved, 8, 200},
		{"Nested", Nested, 4, 30},
	} {
		m, err := cfg.Compile(tc.setup)
		if err != nil {
			t.Fatal(tc.name, cfg, err)
		}
		want := tc.runs
		if cfg.SharedMemory {
			want = tc.sharedRuns
		}
		for _, o := range []st.Options{{Exhaustive: true}, {Reduction: st.ReductionDPOR, Verify: true}} {
			got, err := m.Explore(o)
			if err != nil || !got.Complete || o.Exhaustive && got.Runs != want {
				t.Errorf("%s (shared=%t, mode=%d, exhaustive=%t): %+v, %v", tc.name, cfg.SharedMemory, cfg.Mode, o.Exhaustive, got, err)
			}
		}
	}
}
