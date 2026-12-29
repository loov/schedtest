package agreement

import (
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/loov/schedtest"
)

// run gives each runner the same exploration and reporting signature.
type run func(schedtest.Options) (schedtest.Stats, error)

// Compare visible steps and failure categories against native Go.
func nativeReference(t *testing.T, setup func(*schedtest.Scenario), want string) func(string, run) {
	t.Helper()
	native := setup
	if want == "deadlock" {
		// Native Go needs a cleanup hook to release the blocked reader after
		// recording the deadlock. Copied runners can discard the snapshot.
		native = func(s *schedtest.Scenario) {
			data := make(chan int, 1)
			s.Stop = func() { close(data) }
			s.Go("reader", func(a *schedtest.Actor) { a.Step("read"); <-data })
		}
	}
	var baseline map[string]bool
	compare := func(name string, explore run) {
		t.Helper()
		traces := map[string]bool{}
		st, err := explore(schedtest.Options{Exhaustive: true, Trace: func(path []schedtest.Choice) {
			trace := ""
			for _, c := range path {
				switch c.Label {
				case "read", "write", "odd", "even", "high", "low":
					trace += fmt.Sprintf("%d:%s ", c.Actor, c.Label)
				}
			}
			traces[trace] = true
		}})
		var violation schedtest.Violation
		var deadlock schedtest.Deadlock
		switch want {
		case "invariant":
			if !errors.As(err, &violation) {
				t.Fatalf("%s missed lost update: %v", name, err)
			}
		case "deadlock":
			if !errors.As(err, &deadlock) {
				t.Fatalf("%s missed deadlock: %v", name, err)
			}
		default:
			if err != nil || !st.Complete || len(traces) != 20 {
				t.Fatalf("%s %v %v %v", name, st, err, traces)
			}
			if baseline == nil {
				baseline = traces
			}
			if !maps.Equal(traces, baseline) {
				for _, pair := range [][2]map[string]bool{{traces, baseline}, {baseline, traces}} {
					for trace := range pair[0] {
						if !pair[1][trace] {
							t.Fatalf("%s disagrees with native for %q", name, trace)
						}
					}
				}
			}
		}
	}
	compare("native", func(o schedtest.Options) (schedtest.Stats, error) { return schedtest.Explore(t, native, o) })
	return compare
}

// TestCompiledAgreement compares native Go with SSA in a package that
// contains no generated plan, register blocks or interpreter entry point.
func TestCompiledAgreement(t *testing.T) {
	schedtest.RunTest(t, func(t *testing.T) {
		for _, tc := range []struct {
			setup func(*schedtest.Scenario)
			want  string
		}{{Compute, ""}, {Lost, "invariant"}, {Stuck, "deadlock"}} {
			compare := nativeReference(t, tc.setup, tc.want)
			for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
				cfg := schedtest.ModelConfig{Mode: mode}
				m, err := cfg.Compile(tc.setup)
				if err != nil {
					t.Fatal(err)
				}
				compare(fmt.Sprintf("compiled SSA mode %d", mode), m.Explore)
			}
		}
	})
}
