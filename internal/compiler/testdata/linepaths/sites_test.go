package linepaths

import (
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/compiler/testdata/linepaths/redirect"
)

func TestPaths(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, cfg := range []schedtest.ModelConfig{{}, {MaxInstructions: 10000}, {SharedMemory: true, MaxInstructions: 10000}} {
			for _, tc := range []struct {
				setup func(*schedtest.Scenario)
				runs  int
			}{{first, 1}, {second, 0}, {inline, 2}, {unnamed, 3}, {local, 4}, {redirect.Imported, 5}} {
				m, err := cfg.Compile(tc.setup)
				if err != nil {
					t.Error(err)
					continue
				}
				stats, err := m.Explore(schedtest.Options{})
				if tc.runs == 0 {
					if err == nil || !strings.Contains(err.Error(), "second") {
						t.Errorf("second returned %v", err)
					}
				} else if err != nil || stats.Runs != tc.runs {
					t.Errorf("got %d runs and %v, want %d runs", stats.Runs, err, tc.runs)
				}
			}
			m, err := cfg.CompileCase(7, withInput)
			if err != nil {
				t.Error(err)
			} else if _, err := m.Explore(schedtest.Options{}); err != nil {
				t.Error(err)
			}
		}
	})
}

// Only the absolute spelling is ambiguous. With trimmed paths the
// runtime can report a distinct filename for the local setup.
func TestOverlap(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		file := func(setup func(*schedtest.Scenario)) string {
			fn := runtime.FuncForPC(reflect.ValueOf(setup).Pointer())
			path, _ := fn.FileLine(fn.Entry())
			return path
		}
		same := file(overlap) == file(redirect.Overlap)
		for i, setup := range []func(*schedtest.Scenario){overlap, redirect.Overlap} {
			m, err := schedtest.Compile(setup)
			if same {
				if err == nil || !strings.Contains(err.Error(), "put each scenario on its own line") {
					t.Fatalf("ambiguous setup returned %v", err)
				}
				continue
			}
			if err != nil {
				t.Fatal(err)
			}
			if stats, err := m.Explore(schedtest.Options{}); err != nil || stats.Runs != i+6 {
				t.Fatalf("got %d runs and %v, want %d runs", stats.Runs, err, i+6)
			}
		}
	})
}
