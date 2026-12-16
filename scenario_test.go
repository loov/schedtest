package schedtest

import (
	"strings"
	"testing"
)

// TestScenario checks that the scenario explores both possible orders of its
// actors.
func TestScenario(t *testing.T) {
	n := 0
	stats := Test(t, func(s *Scenario) {
		count := 0
		s.Group("add", 2, func(*Actor) { count++ })
		s.Invariant(func() bool { n++; return count <= 2 })
	}, Options{})
	if !stats.Complete || stats.Runs != 2 || n != 4 {
		t.Fatal(stats, n)
	}
}

// TestExhaustive checks that exhaustive search follows every path even after
// states merge.
func TestExhaustive(t *testing.T) {
	p := Plan[int]{Machine: Machine[int]{Actors: 1,
		Offer: func(s, i int) (string, int) {
			if s < 2 {
				return "same", 2
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return s + 1 },
	}}
	if stats := p.Test(t, Options{}); stats.Runs != 3 {
		t.Fatal(stats)
	}
	if stats := p.Test(t, Options{Exhaustive: true}); stats.Runs != 4 {
		t.Fatal(stats)
	}
}

// TestTimerCancellation checks that ending a replay prefix stops a timer
// callback at its next step.
func TestTimerCancellation(t *testing.T) {
	Test(t, func(s *Scenario) {
		s.AfterFunc("alarm", 0, func(a *Actor) { a.Step("later"); panic("ran cancelled operation") })
	}, Options{Schedule: "0"})
}

// TestShortNativeFailure checks that a shortened failure points to the
// offending native actor and source line.
func TestShortNativeFailure(t *testing.T) {
	_, err := runScenario(t, func(r *Run) {
		s := Scenario{r}
		var wrong bool
		s.Go("unrelated", func(*Actor) {})
		s.Go("offender", func(*Actor) { wrong = true })
		s.Invariant(func() bool { return !wrong })
	}, Options{})
	f, ok := err.(*Failure)
	if !ok || Schedule(f.Shorter) != "1" || !strings.Contains(f.Details, "offender scenario_test.go:") || strings.Contains(f.Details, "unrelated") {
		t.Fatal(err)
	}
}

// TestNativeWaitDiagnostic checks the invariant diagnostic after a blocked
// native receiver wakes.
func TestNativeWaitDiagnostic(t *testing.T) {
	_, err := runScenario(t, func(r *Run) {
		s := Scenario{r}
		done := make(chan struct{})
		received := false
		s.Go("wait", func(a *Actor) { a.Step("receive"); <-done; received = true })
		s.Go("close", func(a *Actor) { a.Step("signal"); close(done) })
		s.Invariant(func() bool { return !received })
	}, Options{})
	if err == nil || !strings.Contains(err.Error(), "invariant failed") {
		t.Fatal(err)
	}
}
