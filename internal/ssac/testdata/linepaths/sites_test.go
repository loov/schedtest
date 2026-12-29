package linepaths

import (
	"strings"
	"testing"

	st "github.com/loov/schedtest"
)

func TestPaths(t *testing.T) {
	st.Run(t, func(t *testing.T) {
		for _, cfg := range []st.ModelConfig{{}, {MaxInstructions: 10000}, {SharedMemory: true, MaxInstructions: 10000}} {
			for _, tc := range []struct {
				setup func(*st.Scenario)
				runs  int
			}{{first, 1}, {second, 0}, {inline, 2}, {unnamed, 3}} {
				m, err := cfg.Compile(tc.setup)
				if err != nil {
					t.Error(err)
					continue
				}
				stats, err := m.Explore(st.Options{})
				if tc.runs == 0 {
					if err == nil || !strings.Contains(err.Error(), "second") {
						t.Errorf("second returned %v", err)
					}
				} else if err != nil || stats.Runs != tc.runs {
					t.Errorf("got %d runs and %v, want %d runs", stats.Runs, err, tc.runs)
				}
			}
			m, err := st.CompileCaseWithConfig(cfg, 7, withInput)
			if err != nil {
				t.Error(err)
			} else if _, err := m.Explore(st.Options{}); err != nil {
				t.Error(err)
			}
		}
	})
}
