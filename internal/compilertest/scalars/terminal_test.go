package scalars

import (
	"errors"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest"
)

func fatalSuffix(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		n := a.Choose("n", 2)
		a.Fatal("stop")
		if n == 1 {
			panic("unreachable")
		}
	})
}

func TestTerminalChoice(t *testing.T) {
	fixturetest.RequireSnapshot(t, fatalSuffix)
	m, err := schedtest.Compile(fatalSuffix)
	if err != nil {
		t.Fatal(err)
	}
	for _, schedule := range []string{"0,0", "0,0.1"} {
		_, err = m.Explore(schedtest.Options{Schedule: schedule})
		if _, ok := errors.AsType[schedtest.Violation](err); !ok {
			t.Error(schedule, err)
		}
	}
}
