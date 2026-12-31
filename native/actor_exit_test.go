package native

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// TestActorTestExit checks that an actor that ends through the testing package
// fails the path with its schedule. The path would otherwise go on as if the
// actor had returned. The test handles are zero, so that they do not end this
// test.
func TestActorTestExit(t *testing.T) {
	type embedded struct{ *testing.T }
	handle := func() *testing.T { return new(testing.T) }
	for name, exit := range map[string]func(a *Actor){
		"FailNow":        func(*Actor) { handle().FailNow() },
		"SkipNow":        func(*Actor) { handle().SkipNow() },
		"benchmark":      func(*Actor) { new(testing.B).FailNow() },
		"interface":      func(*Actor) { testing.TB(handle()).FailNow() },
		"embedded":       func(*Actor) { embedded{handle()}.FailNow() },
		"method value":   func(*Actor) { f := handle().FailNow; f() },
		"deferred":       func(*Actor) { defer handle().FailNow() },
		"recover":        func(*Actor) { defer func() { _ = recover() }(); handle().FailNow() },
		"Goexit after":   func(*Actor) { defer runtime.Goexit(); handle().FailNow() },
		"Goexit before":  func(*Actor) { defer handle().FailNow(); runtime.Goexit() },
		"parks in defer": func(a *Actor) { defer a.Step("cleanup"); handle().FailNow() },
		"deep": func(*Actor) {
			var down func(int)
			down = func(n int) {
				if n == 0 {
					handle().FailNow()
				}
				down(n - 1)
			}
			down(300)
		},
	} {
		// Only one of the two orders reaches the exit.
		var first int
		body := func(a *Actor) {
			a.Step("work")
			if first == 0 {
				first = a.Index() + 1
			}
			if a.Index() == 1 && first == 2 {
				exit(a)
			}
		}
		for api, setup := range map[string]func(*Scheduler){
			"Scheduler": func(r *Scheduler) { first = 0; r.Go(body); r.Go(body) },
			"Scenario":  func(r *Scheduler) { first = 0; r.scenario = true; (&Scenario{r}).Group("g", 2, body) },
		} {
			st, err := searchPaths(t, setup, Options{})
			f, ok := search.Find[*Failure](err)
			if !ok || st.Complete || !strings.Contains(err.Error(), "use Actor.Fatal") {
				t.Errorf("%s, %s: %+v, %v", name, api, st, err)
				continue
			}
			if _, again := searchPaths(t, setup, Options{Schedule: Schedule(f.Path)}); again == nil || !strings.Contains(again.Error(), "use Actor.Fatal") {
				t.Errorf("%s, %s: the replay of %v returned %v", name, api, f.Path, again)
			}
		}
	}
}

// TestActorTestExitTimer checks a function that a timer runs.
func TestActorTestExitTimer(t *testing.T) {
	_, err := searchPaths(t, func(r *Scheduler) {
		r.AfterFunc("timer", time.Second, func(*Actor) { new(testing.T).FailNow() })
	}, Options{})
	if err == nil || !strings.Contains(err.Error(), "use Actor.Fatal") {
		t.Error(err)
	}
}

// TestActorGoexit checks that an actor may end with runtime.Goexit, as any
// goroutine may, also from a function that the testing package called.
func TestActorGoexit(t *testing.T) {
	for name, exit := range map[string]func(a *Actor){
		"plain":    func(*Actor) { runtime.Goexit() },
		"helper":   func(*Actor) { func() { defer func() {}(); runtime.Goexit() }() },
		"deferred": func(*Actor) { defer runtime.Goexit() },
		"called by testing": func(*Actor) {
			testing.AllocsPerRun(1, func() { runtime.Goexit() })
		},
		"testing returned": func(*Actor) { new(testing.T).Fail(); runtime.Goexit() },
		"stopped Step":     func(a *Actor) { a.Step("again") },
	} {
		var ran []int
		st, err := searchPaths(t, func(r *Scheduler) {
			r.scenario = true
			ran = nil
			(&Scenario{r}).Group("g", 2, func(a *Actor) {
				defer func() { ran = append(ran, a.Index()) }()
				exit(a)
			})
		}, Options{})
		slices.Sort(ran)
		if err != nil || !st.Complete || !slices.Equal(ran, []int{0, 1}) {
			t.Errorf("%s: %+v, %v, ran %v", name, st, err, ran)
		}
	}
}

// A replay can stop while testing is unwinding through a parked defer.
// Cancelling that defer must not erase the reason the actor was exiting.
func TestActorTestExitPrefix(t *testing.T) {
	for _, tt := range []struct {
		name string
		exit func(*testing.T)
		want bool
	}{
		{"fail", (*testing.T).FailNow, true},
		{"skip", (*testing.T).SkipNow, true},
		{"goexit", func(*testing.T) { runtime.Goexit() }, false},
		{"return", func(*testing.T) {}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Explore(t, func(s *Scenario) {
				s.Go("exit", func(a *Actor) {
					defer a.Step("cleanup")
					tt.exit(new(testing.T))
				})
			}, Options{Schedule: "0"})
			if tt.want && (err == nil || !strings.Contains(err.Error(), "use Actor.Fatal")) || !tt.want && err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A panic can leave the actor during formatting, including through a
// testing method. Only a deliberate Goexit in the actor counts as a return.
func TestActorPanicExit(t *testing.T) {
	for name, exit := range exitKinds {
		for _, payload := range []any{exitFormat{exit}, exitError{exit}} {
			st, err := searchPaths(t, func(r *Scheduler) { r.Go(func(*Actor) { panic(payload) }) }, Options{})
			f, _ := search.Find[*Failure](err)
			p, ok := search.Find[*PanicFailure](err)
			if st.Complete || !ok || f == nil || f.Reproducer() != nil || search.ModelFailure(p) {
				t.Errorf("%s %T: %+v %v", name, payload, st, err)
			}
		}
	}
}
func TestActorFailureBeforePoll(t *testing.T) {
	_, err := searchPaths(t, func(r *Scheduler) {
		failed := false
		r.Go(func(a *Actor) {
			a.Await("wait", func() int {
				if failed {
					panic("polled after failure")
				}
				return 0
			})
		})
		r.Go(func(a *Actor) { failed = true; a.Fatal("first") })
	}, Options{})
	v, ok := search.Find[Violation](err)
	if !ok || v != "first" {
		t.Fatal(err)
	}
}

// exitError and exitFormat leave the goroutine when something formats them.
type exitError struct{ exit func() }

func (e exitError) Error() string { e.exit(); return "error" }

type exitFormat struct{ exit func() }

func (e exitFormat) Format(fmt.State, rune) { e.exit() }

// exitKinds are the ways for a callback to leave its goroutine. The test
// handles are zero, so that they do not end this test.
var exitKinds = map[string]func(){
	"Goexit":  runtime.Goexit,
	"FailNow": func() { new(testing.T).FailNow() },
	"SkipNow": func() { new(testing.T).SkipNow() },
}

// An argument's Format or Error method can leave the actor during
// formatting. The attempted assertion must still fail the path.
func TestActorFatalExit(t *testing.T) {
	for name, exit := range exitKinds {
		for _, payload := range []any{exitFormat{exit}, &exitError{exit}} {
			for _, formatted := range []bool{false, true} {
				setup := func(s *Scenario) {
					s.Go("act", func(a *Actor) {
						if formatted {
							fatalf := a.Fatalf
							fatalf("bad: %v", payload)
						}
						a.Fatal(payload)
					})
				}
				for _, route := range []string{"", "0"} {
					st, err := Explore(t, setup, Options{Schedule: route})
					p, ok := search.Find[*PanicFailure](err)
					if st.Complete || !ok || p.Origin != search.ActorAssertion || !search.Has[Violation](err) {
						t.Errorf("%s %T formatted=%v route=%q: %+v %v", name, payload, formatted, route, st, err)
					}
				}
			}
		}
	}
}
