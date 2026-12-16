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

// check compares visible steps and failure categories across runners using
// native Go as a reference.
func check(t *testing.T, setup func(*schedtest.Scenario), generated run, want string) {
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
	compare("generated", generated)
	for _, tc := range []struct {
		name string
		cfg  schedtest.ModelConfig
	}{
		{"reference", schedtest.ModelConfig{Mode: schedtest.ModelReference}},
		{"interpreter", schedtest.ModelConfig{Interpret: true}},
		{"compiled", schedtest.ModelConfig{}},
	} {
		m, err := tc.cfg.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		if want == "" && tc.name == "compiled" && m.CompiledBlocks == 0 {
			t.Fatal("missing compiled blocks")
		}
		compare(tc.name, m.Explore)
	}
}

// TestAgreement covers a successful computation, an invariant failure and a
// blocked receive.
func TestAgreement(t *testing.T) {
	check(t, Compute, newCompute().Explore, "")
	check(t, Lost, newLost().Explore, "invariant")
	check(t, Stuck, newStuck().Explore, "deadlock")
}
