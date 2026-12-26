package schedtest

import (
	"strings"
	"testing"
	"time"
)

// failsLike checks that replaying err with the options of its search reports
// the same failure.
func failsLike[S comparable](t *testing.T, name string, m Machine[S], o Options, err error, want string) {
	t.Helper()
	f, ok := err.(*Failure)
	if !ok || !strings.Contains(err.Error(), want) {
		t.Errorf("%s: got %v, want %q", name, err, want)
		return
	}
	if strings.Contains(f.Details, "did not reproduce") {
		t.Errorf("%s: %v", name, err)
	}
	o.Schedule = Schedule(f.Path)
	if _, err := m.Explore(o); err == nil || failureSignature(err.(*Failure).Cause) != failureSignature(f.Cause) {
		t.Errorf("%s: replay ended with %v, want %v", name, err, want)
	}
}

// TestReplayOrder checks machines with two reasons to fail on one path.
func TestReplayOrder(t *testing.T) {
	panicAt := func(n int, text string) func(int) bool {
		return func(s int) bool {
			if s == n {
				panic(text)
			}
			return false
		}
	}
	line := func(change func(*Machine[int])) Machine[int] {
		m := Machine[int]{Actors: 1,
			Offer: func(s, _ int) (string, int) {
				if s < 3 {
					return "x", 1
				}
				return "", 0
			},
			Resume: func(s int, _ Choice) int { return s + 1 },
			Site:   func(int, int) string { return "line.go:1" }}
		change(&m)
		return m
	}
	fails := func(int) error { return Violation("end") }
	for name, tt := range map[string]struct {
		m    Machine[int]
		o    Options
		want string
	}{
		"eventually before terminal": {line(func(m *Machine[int]) {
			m.Terminal, m.Eventually = fails, panicAt(3, "eventually")
		}), Options{}, "eventually"},
		"eventually after check": {line(func(m *Machine[int]) {
			m.Eventually = panicAt(2, "eventually")
			m.Check = func(s int) error { return when(s == 2, Violation("check")) }
		}), Options{}, "check"},
		"eventually before a later check": {line(func(m *Machine[int]) {
			m.Eventually = panicAt(1, "eventually")
			m.Check = func(s int) error { return when(s == 2, Violation("check")) }
		}), Options{}, "eventually"},
		"workers": {line(func(m *Machine[int]) {
			m.Eventually = panicAt(1, "eventually")
			m.Check = func(s int) error { return when(s == 2, Violation("check")) }
		}), Options{Workers: 2}, "eventually"},
		"goal": {line(func(m *Machine[int]) {
			m.goals = []goal[int]{{"g", panicAt(2, "goal")}}
		}), Options{}, "goal"},
		"goal in the initial state": {line(func(m *Machine[int]) {
			m.goals = []goal[int]{{"g", panicAt(0, "goal")}}
		}), Options{}, "goal"},
		"goal before transition": {line(func(m *Machine[int]) {
			m.goals = []goal[int]{{"g", panicAt(2, "goal")}}
			m.CheckTransition = func(_ int, _ Choice, s int) error { return when(s == 2, Violation("transition")) }
		}), Options{}, "goal"},
		"first response pending": {line(func(m *Machine[int]) {
			m.Responses = []Response[int]{
				{"a", func(s int) bool { return s == 1 }, panicAt(3, "a then")},
				{"b", panicAt(2, "b when"), func(int) bool { return false }},
			}
		}), Options{}, "a then"},
		"second response first": {line(func(m *Machine[int]) {
			m.Responses = []Response[int]{
				{"a", panicAt(2, "a when"), func(int) bool { return false }},
				{"b", func(s int) bool { return s == 1 }, func(int) bool { return false }},
			}
		}), Options{}, "b: eventual condition unmet"},
	} {
		_, err := tt.m.Explore(tt.o)
		failsLike(t, name, tt.m, tt.o, err, tt.want)
	}
}

// TestTracePanic checks that a panic in Trace is a failure of the path, also
// when the path replays. It must not hide an earlier failure.
func TestTracePanic(t *testing.T) {
	o := Options{Trace: func([]Choice) { panic("trace") }}
	m := twoWriters()
	_, err := m.Explore(o)
	failsLike(t, "search", m, o, err, "trace")
	m.Check = func([2]int) error { return Violation("check") }
	_, err = m.Explore(o)
	failsLike(t, "check", m, o, err, "check")

	// Trace panics after the replay already has a panic to report.
	m.Check = func([2]int) error { panic("model") }
	_, err = m.Explore(o)
	f := err.(*Failure)
	o.Schedule = Schedule(f.Path)
	_, replay := m.Explore(o)
	if !f.Matches(replay) {
		t.Errorf("replay lost the model panic: %v", replay)
	}
	if _, err := replay.(*Failure).ReplayOptions(); err != nil {
		t.Error(err)
	}
}

// TestScriptOrder checks that a script reports what a search finds first:
// Eventually before a response.
func TestScriptOrder(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var n int
		s.Go("a", func(a *Actor) { a.Step("x"); n++ })
		s.Eventually(func() bool { return n > 1 })
		s.LeadsTo("close", func() bool { return n == 0 }, func() bool { return n > 1 })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, want := m.Explore(Options{})
	var script Script
	script.Run("a")
	_, got := script.execute(m, true)
	f, ok := want.(*Failure)
	if !ok || got == nil || failureSignature(got.(*Failure).Cause) != failureSignature(f.Cause) || strings.Contains(got.Error(), "close") {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestNativeEventuallyPanic checks that the reference run of a native replay
// evaluates Eventually, so it reproduces a panic there.
func TestNativeEventuallyPanic(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var n int
		s.Go("a", func(a *Actor) { a.Step("x"); n++ })
		s.Eventually(func() bool {
			if n == 1 {
				panic("eventually")
			}
			return false
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(Options{})
	if r, err := m.ReplayNative(t, failure); err != nil || !r.Reproduced {
		t.Errorf("reproduced %v: %v\nreference %v\nnative %v\nmodel %v", r.Reproduced, err, r.Reference, r.Native, failure)
	}
}

func TestTracePanicBeforeProgressChecks(t *testing.T) {
	for _, name := range []string{"when", "then", "eventually"} {
		t.Run(name, func(t *testing.T) {
			fail := func(int) bool { panic(name) }
			yes := func(int) bool { return true }
			m := Machine[int]{Offer: func(int, int) (string, int) { return "", 0 }, Resume: func(s int, _ Choice) int { return s }}
			o := Options{Trace: func([]Choice) { panic("trace") }}
			switch name {
			case "when":
				m.Responses = []Response[int]{{"trigger", fail, yes}}
			case "then":
				m.Responses = []Response[int]{{"trigger", yes, fail}}
			case "eventually":
				o.Workers = 2
				m.Eventually = fail
			}
			_, err := m.Explore(o)
			failsLike(t, name, m, o, err, "panic: "+name)
		})
	}
}

func TestTraceAtMergedLimit(t *testing.T) {
	m := Machine[int]{Actors: 1, Offer: func(int, int) (string, int) { return "loop", 1 }, Resume: func(s int, _ Choice) int { return s }}
	for _, native := range []bool{false, true} {
		run := m.Explore
		if native {
			run = func(o Options) (Stats, error) {
				return Explore(t, func(s *Scenario) {
					s.State = func(*State) {}
					s.Go("loop", func(a *Actor) {
						for {
							a.Step("loop")
						}
					})
				}, o)
			}
		}
		for _, limit := range []int{2, 3} {
			for _, schedule := range []string{"", "0,0"} {
				_, err := run(Options{MaxSteps: limit, Schedule: schedule, Trace: func([]Choice) { panic("trace") }})
				if limit == 2 && !has[pathLimit](err) || limit == 3 && !has[*panicFailure](err) {
					t.Errorf("native %v, limit %d, schedule %q: %v", native, limit, schedule, err)
				}
			}
		}
	}
}

// A merge can end a path before the search polls the other offers.
func TestTraceAtMerge(t *testing.T) {
	for _, callback := range []string{"offer", "delay"} {
		m := Machine[int]{Actors: 2, Offer: func(_ int, id int) (string, int) {
			if callback == "offer" && id == 1 {
				panic(callback)
			}
			return "loop", 1
		}, Resume: func(s int, _ Choice) int { return s }}
		if callback == "delay" {
			m.Delay = func(int) time.Duration { panic(callback) }
		}
		for _, workers := range []int{1, 2} {
			o := Options{Workers: workers, Trace: func([]Choice) { panic("trace") }}
			_, err := m.Explore(o)
			failsLike(t, callback, m, o, err, "panic: "+callback)
		}
	}
}
