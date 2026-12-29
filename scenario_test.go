package schedtest

import (
	"errors"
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

// TestPlanExhaustive checks that Plan.Test passes Exhaustive through, so
// the search follows every path even after states merge.
func TestPlanExhaustive(t *testing.T) {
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
	_, err := runScenario(t, func(r *Scheduler) {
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
	_, err := runScenario(t, func(r *Scheduler) {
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
			register(&Scenario{&Scheduler{}})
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
	_, err := runScenario(t, func(r *Scheduler) { r.scenario = true; setup(&Scenario{r}) }, Options{})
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

// trackedInt is an Encoder for one actor local.
type trackedInt int

func (n *trackedInt) EncodeState(s *State) { s.Int(int(*n)) }

// TestTrackAfterStep checks that Track panics once the actor has taken a
// step, while scenario actors and timer callbacks may call it first thing.
func TestTrackAfterStep(t *testing.T) {
	_, err := runScenario(t, func(r *Scheduler) {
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
	Test(t, func(s *Scenario) {
		s.Go("actor", func(a *Actor) { var n trackedInt; a.Track(&n); a.Step("work") })
		s.AfterFunc("timer", 0, func(a *Actor) { var n trackedInt; a.Track(&n); a.Step("work") })
		s.State = func(*State) {}
	}, Options{})
}

// TestEnterArgumentsAudit checks that Enter encodes its arguments with the
// search's encoding, so an audit sees a stale Fragment in them.
func TestEnterArgumentsAudit(t *testing.T) {
	_, err := runScenario(t, func(r *Scheduler) {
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
		} else if modelFailure(f.Cause) {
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
		if r := recover(); r == nil || !strings.Contains(string(r.(misuse)), "stale fragment") {
			t.Fatal(r)
		}
	}()
	f.Append(&s, encode)
}

// TestNativeTransition checks that Transition compares the observation
// before and after the same step and reports its registration site.
func TestNativeTransition(t *testing.T) {
	_, err := Explore(t, func(s *Scenario) {
		n := 0
		s.Go("up", func(a *Actor) { a.Step("inc"); n++ })
		s.Go("down", func(a *Actor) { a.Step("dec"); n-- })
		Transition(s, func() int { return n }, func(before, after int) bool { return after >= before })
	}, Options{})
	if err == nil || !strings.Contains(err.Error(), "scenario_test.go:") || !strings.Contains(err.Error(), "dec") {
		t.Fatal(err)
	}
}

// TestPlanReplayEventually checks that Replay evaluates Eventually on the
// snapshot passed to the check callback, not only on the initial state.
func TestPlanReplayEventually(t *testing.T) {
	p := Plan[int]{
		Machine: Machine[int]{Actors: 1,
			Offer: func(s, i int) (string, int) {
				if s == 0 {
					return "finish", 1
				}
				return "", 0
			},
			Resume:     func(int, Choice) int { return 1 },
			Eventually: func(s int) bool { return s == 1 },
		},
		Setup: func(r *Scheduler, initial int, check func(int) error) {
			state := initial
			r.Go(func(a *Actor) {
				if a.Step("finish") {
					state = 1
				}
			})
			r.Check = func() error { return check(state) }
		},
	}
	if stats := p.Replay(t, Options{}); stats.Runs != 1 {
		t.Fatal(stats)
	}
}

func TestLateConditions(t *testing.T) {
	yes := func() bool { return true }
	for name, register := range map[string]func(*Scenario){
		"invariant":  func(s *Scenario) { s.Invariant(yes) },
		"eventually": func(s *Scenario) { s.Eventually(yes) },
		"predicate":  func(s *Scenario) { s.Predicate("yes", yes) },
		"transition": func(s *Scenario) { Transition(s, yes, func(bool, bool) bool { return true }) },
	} {
		_, err := Explore(t, func(s *Scenario) {
			s.Go("late", func(*Actor) { register(s) })
		}, Options{})
		if p, ok := find[*panicFailure](err); !ok || !p.misuse {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err := Explore(t, func(s *Scenario) {
		s.Eventually(func() bool { s.Invariant(yes); return true })
	}, Options{})
	if p, ok := find[*panicFailure](err); !ok || !p.misuse {
		t.Errorf("initial progress check: %v", err)
	}
}
