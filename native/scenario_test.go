package native

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
)

// TestShortNativeFailure checks that a shortened failure points to the
// offending native actor and source line.
func TestShortNativeFailure(t *testing.T) {
	_, err := ExploreScheduler(t, func(r *Scheduler) {
		s := Scenario{r}
		var wrong bool
		s.Go("unrelated", func(*Actor) {})
		s.Go("offender", func(*Actor) { wrong = true })
		s.Invariant(func() bool { return !wrong })
	}, Options{})
	f, ok := err.(*Failure)
	if !ok || Schedule(f.Shorter) != "1" || !strings.Contains(f.Details, "offender ./scenario_test.go:") || strings.Contains(f.Details, "unrelated") {
		t.Fatal(err)
	}
}

// TestNativeWaitDiagnostic checks the invariant diagnostic after a blocked
// native receiver wakes.
func TestNativeWaitDiagnostic(t *testing.T) {
	_, err := ExploreScheduler(t, func(r *Scheduler) {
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
		"Transition observe":  func(s *Scenario) { Transition[int](s, nil, func(int, int) error { return nil }) },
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
			register(&Scenario{&Scheduler{}})
		}()
	}
}

// trackedInt is an Encoder for one actor local.
type trackedInt int

func (n *trackedInt) EncodeState(s *State) { s.Int(int(*n)) }

// TestTrackAfterStep checks that Track panics once the actor has taken a
// step, while scenario actors and timer callbacks may call it first thing.
func TestTrackAfterStep(t *testing.T) {
	_, err := ExploreScheduler(t, func(r *Scheduler) {
		r.Go(func(a *Actor) {
			var n trackedInt
			if a.Step("first") {
				a.Track(&n)
			}
		})
		r.State = func(*State) {}
	}, Options{})
	if err == nil || !strings.Contains(err.Error(), "before the first step") {
		t.Fatal(err)
	}
	Search(t, forScenario(func(s *Scenario) {
		s.Go("actor", func(a *Actor) { var n trackedInt; a.Track(&n); a.Step("work") })
		s.AfterFunc("timer", 0, func(a *Actor) { var n trackedInt; a.Track(&n); a.Step("work") })
		s.State = func(*State) {}
	}), Options{})
}

// TestEnterArgumentsAudit checks that Enter encodes its arguments with the
// search's encoding, so an audit sees a stale Fragment in them.
func TestEnterArgumentsAudit(t *testing.T) {
	_, err := ExploreScheduler(t, func(r *Scheduler) {
		var args Fragment
		r.Go(func(a *Actor) {
			for i := range 2 {
				a.Enter("call", func(s *State) { args.Append(s, func(s *State) { s.Int(i) }) })()
			}
		})
		r.State = func(*State) {}
	}, Options{Audit: true})
	if err == nil || !strings.Contains(err.Error(), "stale fragment") {
		t.Fatal(err)
	}
}

// TestMisuse checks that a wrong use of the API fails the search without
// counting as a failure of the code under test.
func TestMisuse(t *testing.T) {
	encoder := encoderFunc(func(*State) {})
	yes := func() bool { return true }
	for name, setup := range map[string]func(*Scenario){
		"unnamed predicate":   func(s *Scenario) { s.Predicate("", yes) },
		"duplicate predicate": func(s *Scenario) { s.Predicate("p", yes); s.Predicate("p", yes) },
		"nil frame":           func(s *Scenario) { s.Go("a", func(a *Actor) { a.Track(nil) }) },
		"late frame":          func(s *Scenario) { s.Go("a", func(a *Actor) { a.Step("x"); a.Track(encoder) }) },
		"nil state": func(s *Scenario) {
			s.State = func(st *State) { st.Add("x", nil) }
			s.Go("a", func(a *Actor) { a.Step("x") })
		},
	} {
		_, err := Explore(t, setup, Options{})
		f, ok := errors.AsType[*Failure](err)
		if !ok || !strings.Contains(err.Error(), "schedtest: ") {
			t.Errorf("%s: %v", name, err)
		} else if search.ModelFailure(f.Cause) {
			t.Errorf("%s: blamed the code under test: %v", name, err)
		}
	}
}

type encoderFunc func(*State)

func (f encoderFunc) EncodeState(s *State) { f(s) }

// TestFragmentAudit checks that an audit catches a write without
// Invalidate and that Invalidate picks up the new contents.
func TestFragmentAudit(t *testing.T) {
	var f Fragment
	n := 0
	encode := func(s *State) { s.Int(n) }
	s := State{encoding: encoding{audit: true}}
	f.Append(&s, encode)
	first := f.digest
	n++
	f.Invalidate()
	f.Append(&s, encode)
	if f.digest == first {
		t.Fatal("Invalidate kept the old digest")
	}
	n++
	defer func() {
		if r := recover(); r == nil || !strings.Contains(string(r.(search.Misuse)), "stale fragment") {
			t.Fatal(r)
		}
	}()
	f.Append(&s, encode)
}

func TestLateConditions(t *testing.T) {
	yes := func() bool { return true }
	for name, register := range map[string]func(*Scenario){
		"invariant":  func(s *Scenario) { s.Invariant(yes) },
		"eventually": func(s *Scenario) { s.Eventually(yes) },
		"predicate":  func(s *Scenario) { s.Predicate("yes", yes) },
		"transition": func(s *Scenario) { Transition(s, yes, func(bool, bool) error { return nil }) },
	} {
		_, err := Explore(t, func(s *Scenario) {
			s.Go("late", func(*Actor) { register(s) })
		}, Options{})
		if p, ok := search.Find[*PanicFailure](err); !ok || search.ModelFailure(p) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := Explore(t, func(s *Scenario) {
		s.Eventually(func() bool { s.Invariant(yes); return true })
	}, Options{})
	if p, ok := search.Find[*PanicFailure](err); !ok || search.ModelFailure(p) {
		t.Errorf("initial progress check: %v", err)
	}
}
