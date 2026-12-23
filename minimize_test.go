package schedtest

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/command"
)

// TestMinimizeSwitches checks that rearranging a failing schedule can reduce
// actor switches without deleting steps.
func TestMinimizeSwitches(t *testing.T) {
	f := Failure{Cause: Fault("failed"), Path: []Choice{{Actor: 0}, {Actor: 1}, {Actor: 0}, {Actor: 1}}}
	f.minimize(func(p []Choice) *Failure {
		if len(p) < 4 {
			return nil
		}
		return &Failure{Path: p, Cause: f.Cause}
	})
	if Schedule(f.Shorter) != "0,0,1,1" || !strings.Contains(f.Error(), "3 to 1 actor switches") {
		t.Fatal(&f)
	}
}

// TestMinimizeDropsUnusedSteps checks that schedtest minimize drops the part
// of a requested schedule that lies after the failure.
func TestMinimizeDropsUnusedSteps(t *testing.T) {
	previous := command.Current
	t.Cleanup(func() { command.Current = previous })
	command.Current = command.Request{Reports: t.TempDir(), Minimize: true}
	m := twoWriters()

	m.Check = func(s [2]int) error {
		if s[0] == 2 {
			return Violation("bad")
		}
		return nil
	}
	withSite := m
	withSite.Site = func([2]int, int) string { return "" }
	native := func(o Options) (Stats, error) {
		return Explore(t, func(s *Scenario) {
			s.Go("a", func(a *Actor) {
				a.Step("x")
				a.Fatal("bad")
			})
			s.Go("b", func(a *Actor) { a.Step("x") })
		}, o)
	}
	for name, explore := range map[string]func(Options) (Stats, error){"value": m.Explore, "withSite": withSite.Explore, "native": native} {
		for _, schedule := range []string{"0,0,1,1", "0,1,0,1"} {
			_, err := explore(Options{Schedule: schedule})
			f, ok := errors.AsType[*Failure](err)
			if !ok || Schedule(f.Reproducer()) != "0,0" {
				t.Errorf("%s: %s ended with %v", name, schedule, err)
			}
		}
	}
	// A failure before the first step leaves nothing to retry.
	if _, err := Explore(t, func(*Scenario) { panic("bad") }, Options{Schedule: "0"}); !errors.As(err, new(*Failure)) {
		t.Error(err)
	}
}
