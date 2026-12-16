package schedtest

import (
	"strings"
	"testing"
)

func TestScenario(t *testing.T) {
	n := 0
	stats := Test(t, func(s *Scenario) {
		count := 0
		s.Group("add", 2, func(a *Actor) { a.Step("increment"); count++ })
		s.Invariant(func() bool { n++; return count <= 2 })
	})
	if !stats.Complete || stats.Runs != 2 || n != 4 {
		t.Fatal(stats, n)
	}
}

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
	if stats := Test(t, p); stats.Runs != 3 {
		t.Fatal(stats)
	}
	if stats := Test(t, p, Exhaustive); stats.Runs != 4 {
		t.Fatal(stats)
	}
}

func TestTimerCancellation(t *testing.T) {
	Test(t, func(s *Scenario) {
		s.AfterFunc("alarm", 0, func(a *Actor) { a.Step("later"); panic("ran cancelled operation") })
	}, WithOptions(Options{Schedule: "0"}))
}

func TestShortNativeFailure(t *testing.T) {
	_, err := runScenario(t, Options{}, func(r *Run) {
		s := Scenario{r}
		var wrong bool
		s.Go("unrelated", func(a *Actor) { a.Step("pause") })
		s.Go("offender", func(a *Actor) { a.Step("break"); wrong = true })
		s.Invariant(func() bool { return !wrong })
	})
	f, ok := err.(*Failure)
	if !ok || Schedule(f.Shorter) != "1" || !strings.Contains(f.Details, "offender scenario_test.go:") || strings.Contains(f.Details, "unrelated") {
		t.Fatal(err)
	}
}

func TestNativeWaitDiagnostic(t *testing.T) {
	_, err := runScenario(t, Options{}, func(r *Run) {
		s := Scenario{r}
		done := make(chan struct{})
		received := false
		s.Go("wait", func(a *Actor) { a.Step("receive"); <-done; received = true })
		s.Go("close", func(a *Actor) { a.Step("signal"); close(done) })
		s.Invariant(func() bool { return !received })
	})
	if err == nil || !strings.Contains(err.Error(), "invariant failed") {
		t.Fatal(err)
	}
}

func TestWithOptionsKeepsEarlierFields(t *testing.T) {
	var o Options
	for _, opt := range []Option{Replay, WithOptions(Options{MaxRuns: 3}), Seed(7), WithOptions(Options{Seed: 9})} {
		opt(&o)
	}
	if !o.Replay || o.MaxRuns != 3 || o.Seed != 9 {
		t.Fatalf("%+v", o)
	}
}
