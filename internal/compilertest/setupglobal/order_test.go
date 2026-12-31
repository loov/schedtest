package setupglobal

import (
	"testing"

	"github.com/loov/schedtest"
)

func TestOperandOrderModels(t *testing.T) {
	for _, shared := range []bool{false, true} {
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			checkOperandOrder(t, schedtest.ModelConfig{Mode: mode, SharedMemory: shared})
		}
	}
}

func TestOperandOrder(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) { checkOperandOrder(t, schedtest.ModelConfig{}) })
}

func checkOperandOrder(t *testing.T, cfg schedtest.ModelConfig) {
	t.Helper()
	for _, tc := range []struct {
		name             string
		setup            func(*schedtest.Scenario)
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
		options := []schedtest.Options{{Exhaustive: true}}
		if cfg.Mode == schedtest.ModelOptimized {
			options = append(options, schedtest.Options{Reduction: schedtest.ReductionDPOR, Verify: true})
		}
		for _, o := range options {
			got, err := m.Explore(o)
			if err != nil || !got.Complete || o.Exhaustive && got.Runs != want {
				t.Errorf("%s (shared=%t, mode=%d, exhaustive=%t): %+v, %v", tc.name, cfg.SharedMemory, cfg.Mode, o.Exhaustive, got, err)
			}
		}
	}
}
