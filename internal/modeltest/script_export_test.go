package modeltest

import (
	"errors"
	"io"
	"testing"

	"github.com/loov/schedtest"
)

func TestPredicatePanicExport(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		done := false
		s.Go("actor", func(*schedtest.Actor) { done = true })
		s.Predicate("now", func() bool { panic("now") })
		s.Predicate("after", func() bool {
			if done {
				panic("after")
			}
			return false
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	var initial, later schedtest.Script
	initial.Expect("now")
	later.Until("actor", "after")
	for _, s := range []schedtest.Script{initial, later} {
		_, err := s.Resolve(m)
		f, ok := errors.AsType[*schedtest.Failure](err)
		if !ok {
			t.Fatal(err)
		}
		if opts, e := f.ReplayOptions(); e == nil {
			t.Errorf("exported %s", opts)
		}
		if err := (schedtest.ModelConfig{}).WriteScenario(io.Discard, "demo", "TestReplay", "setup", f); err != nil {
			t.Fatal(err)
		}
	}
}
