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

// TestScenarioRejectsNilCallbacks checks that registration panics at the
// call site instead of when the search first evaluates the callback.
func TestScenarioRejectsNilCallbacks(t *testing.T) {
	ok := func() bool { return true }
	for name, register := range map[string]func(*Scenario){
		"Invariant":           func(s *Scenario) { s.Invariant(nil) },
		"Transition observe":  func(s *Scenario) { Transition[int](s, nil, func(int, int) bool { return true }) },
		"Transition valid":    func(s *Scenario) { Transition(s, func() int { return 0 }, nil) },
		"Predicate nil":       func(s *Scenario) { s.Predicate("p", nil) },
		"Predicate empty":     func(s *Scenario) { s.Predicate("", ok) },
		"Predicate duplicate": func(s *Scenario) { s.Predicate("p", ok); s.Predicate("p", ok) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: registration did not panic", name)
				}
			}()
			register(&Scenario{&Run{}})
		}()
	}
}

// TestCompiledNilInvariant checks that the interpreter rejects a nil
// invariant during setup like the native runner.
func TestCompiledNilInvariant(t *testing.T) {
	_, err := Compile(func(s *Scenario) {
		s.Invariant(nil)
		s.Go("idle", func(*Actor) {})
	})
	if err == nil || !strings.Contains(err.Error(), "register invariants during setup") {
		t.Fatal(err)
	}
}

// TestDefaultActorNames checks that both runners name unnamed actors by
// their position among registered actors, ignoring goroutines that setup
// starts itself.
func TestDefaultActorNames(t *testing.T) {
	setup := func(s *Scenario) {
		go func() {}()
		broken := false
		s.Go("", func(a *Actor) { a.Step("break"); broken = true })
		s.Invariant(func() bool { return !broken })
	}
	_, err := runScenario(t, func(r *Run) { r.scenario = true; setup(&Scenario{r}) }, Options{})
	if f, ok := err.(*Failure); !ok || !strings.Contains(f.Details, "actor0 ") {
		t.Fatalf("native: %v", err)
	}
	m, err := Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	var script Script
	script.Run("actor0")
	if _, err := script.Resolve(m); err == nil || !strings.Contains(err.Error(), "invariant") {
		t.Fatalf("interpreted: %v", err)
	}
}
