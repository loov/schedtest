package modeltest

import (
	"errors"
	"io"
	"testing"

	"github.com/loov/schedtest"
)

// Without the fair action, the first obligation can fail on a stutter
// before the managed response predicate ever runs.
func TestRegressionManagedResponsePanic(t *testing.T) {
	m, err := (schedtest.ModelConfig{MaxInstructions: 10000}).Compile(func(s *schedtest.Scenario) {
		done := false
		s.Go("actor", func(*schedtest.Actor) { done = true })
		s.Eventually(func() bool { return done })
		s.LeadsTo("response", func() bool { panic("when") }, func() bool { return done })
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"", "[]"} {
		opts := schedtest.Options{Schedule: route, Stutter: true, FairActions: []schedtest.Action{func(schedtest.Choice) bool { return true }}}
		_, err = m.Explore(opts)
		f, ok := errors.AsType[*schedtest.Failure](err)
		if _, fault := errors.AsType[schedtest.Fault](err); !ok || !fault {
			t.Fatal(err)
		}
		if err := (schedtest.ModelConfig{}).WriteScenario(io.Discard, "demo", "TestReplay", "setup", f); err == nil {
			t.Error("exported a model panic without fairness")
		}
		opts.FairActions = nil
		if _, err := m.Explore(opts); !errors.Is(err, schedtest.ProgressError{CycleStart: -1}) {
			t.Fatalf("without fairness: %v", err)
		}
	}
}
