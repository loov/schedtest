package agreement

import (
	"errors"
	"fmt"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

// run gives each runner the same exploration and reporting signature.
type run func(schedtest.Options) (schedtest.Stats, error)

// Compare visible steps and failure categories against native Go.
func nativeReference(t *testing.T, setup func(*schedtest.Scenario), want string) func(string, run) {
	t.Helper()
	nativeSetup := setup
	if want == "deadlock" {
		// Native Go needs a cleanup hook to release the blocked reader after
		// recording the deadlock. Copied runners can discard the snapshot.
		nativeSetup = func(s *schedtest.Scenario) {
			data := make(chan int, 1)
			s.Stop = func() { close(data) }
			s.Go("reader", func(a *schedtest.Actor) { a.Step("read"); <-data })
		}
	}
	// Two actors each offer entry, read, write and the value they wrote.
	// All 8 choose 4 schedules must agree, including both entry points.
	type trace [8]schedtest.Choice
	var baseline map[trace]bool
	compare := func(name string, explore run) {
		t.Helper()
		traces := map[trace]bool{}
		opts := schedtest.Options{Exhaustive: true}
		if want == "" {
			opts.Trace = func(path []schedtest.Choice) {
				if len(path) != len(trace{}) {
					t.Fatalf("%s: unexpected path %v", name, path)
				}
				traces[trace(path)] = true
			}
		}
		st, err := explore(opts)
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
			if err != nil || !st.Complete || st.Runs != 70 || len(traces) != 70 {
				t.Fatalf("%s: %v, %d distinct traces, error %v", name, st, len(traces), err)
			}
			if baseline == nil {
				baseline = traces
				return
			}
			for path := range baseline {
				if !traces[path] {
					t.Fatalf("%s missed native path %v", name, path)
				}
			}
		}
	}
	compare("native", func(o schedtest.Options) (schedtest.Stats, error) { return native.Explore(t, nativeSetup, o) })
	return compare
}

// TestCompiledAgreement compares native Go with the compiled scenario
// in a package that uses the ordinary test boundary.
func TestCompiledAgreement(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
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
