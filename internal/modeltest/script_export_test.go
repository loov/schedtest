package modeltest

import (
	"bytes"
	"errors"
	"io"
	"strings"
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
		var html bytes.Buffer
		if err := f.WriteHTML(&html); err != nil {
			t.Fatal(err)
		}
		for _, report := range []string{f.Error(), html.String()} {
			if strings.Contains(report, "did not reproduce") || !strings.Contains(report, "omits script predicates") {
				t.Errorf("missing reason the predicate was skipped in %.300s", report)
			}
		}
		if opts, e := f.ReplayOptions(); e == nil {
			t.Errorf("exported %s", opts)
		}
		if err := (schedtest.ModelConfig{}).WriteScenario(io.Discard, "demo", "TestReplay", "setup", f); err != nil {
			t.Fatal(err)
		}
	}
}
