package schedtest

import (
	"errors"
	"strings"
	"testing"
)

func TestRepeatedResponse(t *testing.T) {
	m, err := Compile(func(s *Scenario) {
		var n int
		s.LeadsTo("first", func() bool { return n == 1 }, func() bool { return n == 2 })
		s.LeadsTo("every close", func() bool { return n%2 == 1 }, func() bool { return n == 2 })
		s.Go("close", func(a *Actor) { n = 1; a.Step("begin"); n = 2; a.Step("return"); n = 3 })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(Options{})
	var f *Failure
	if !errors.As(err, &f) || !strings.Contains(err.Error(), "every close") {
		t.Fatal(err)
	}
	_, err = m.Explore(Options{Schedule: Schedule(f.Path)})
	if err == nil || !strings.Contains(err.Error(), "every close") {
		t.Fatal(err)
	}
}

func TestOptionalRecovery(t *testing.T) {
	m := Machine[int]{Actors: 2, Offer: func(s, i int) (string, int) {
		if s == i {
			return "move", 1
		}
		return "", 0
	}, Resume: func(s int, c Choice) int { return s + 1 },
		Responses: []Response[int]{{"close", func(s int) bool { return s == 1 }, func(s int) bool { return s == 2 }}}}
	o := Options{Stutter: true, FairActions: []Action{func(c Choice) bool { return c.Actor == 0 }}}
	_, err := m.Explore(o)
	if err == nil {
		t.Fatal("forced optional cancellation")
	}
	o.WeakFair = true
	if _, err := m.Explore(o); err != nil {
		t.Fatal(err)
	}
	m.Actors = 3
	m.Offer = func(s, i int) (string, int) {
		if s == i || s == 1 && i == 2 {
			return "move", 1
		}
		return "", 0
	}
	m.Resume = func(s int, c Choice) int {
		if c.Actor == 2 {
			return s
		}
		return s + 1
	}
	o.WeakFair = false
	o.Stutter = false
	_, err = m.Explore(o)
	var f *Failure
	if !errors.As(err, &f) {
		t.Fatal(err)
	}
	o.Schedule = Schedule(f.Path)
	if _, err = m.Explore(o); err == nil {
		t.Fatal("cycle replay passed")
	}
}

// TestResponsesShareWalk checks every response in one walk of the state
// space and leaves the machine's Eventually in place.
func TestResponsesShareWalk(t *testing.T) {
	resumes := 0
	m := Machine[int]{Actors: 1, Offer: func(s, i int) (string, int) {
		if s < 5 {
			return "move", 1
		}
		return "", 0
	}, Resume: func(s int, c Choice) int { resumes++; return s + 1 }}
	never := func(int) bool { return false }
	count := func(n int) int {
		m.Responses = nil
		for i := range n {
			m.Responses = append(m.Responses, Response[int]{string(rune('a' + i)), never, never})
		}
		resumes = 0
		if _, err := m.Explore(Options{}); err != nil {
			t.Fatal(err)
		}
		return resumes
	}
	if one, three := count(1), count(3); one != three {
		t.Fatal(one, three)
	}
}

// TestResponsePanicPath checks that a panic in a response condition reports
// the path to the state that panicked, and that the path replays.
func TestResponsePanicPath(t *testing.T) {
	line := func(when, then func(int) bool) Machine[int] {
		return Machine[int]{Actors: 1,
			Offer: func(s, _ int) (string, int) {
				if s < 4 {
					return "x", 1
				}
				return "", 0
			},
			Resume:    func(s int, _ Choice) int { return s + 1 },
			Responses: []Response[int]{{Name: "first", When: func(int) bool { return false }, Then: func(int) bool { return true }}, {Name: "r", When: when, Then: then}},
		}
	}
	// at returns a condition that holds in state n and panics in state 3.
	at := func(n int) func(int) bool {
		return func(s int) bool {
			if s == 3 {
				panic("condition")
			}
			return s == n
		}
	}
	always := func(int) bool { return true }
	for name, m := range map[string]Machine[int]{
		"then while pending": line(func(s int) bool { return s == 1 }, at(9)),
		"then at trigger":    line(func(s int) bool { return s == 3 }, at(9)),
		"when":               line(at(9), always),
	} {
		_, err := m.Explore(Options{})
		f, ok := errors.AsType[*Failure](err)
		if !ok || Schedule(f.Path) != "0,0,0" {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if _, err := m.Explore(Options{Schedule: Schedule(f.Path)}); !f.Matches(err) {
			t.Errorf("%s: replay ended with %v", name, err)
		}
	}
	// The search asks Then only while a response is due, so a replay of the
	// same path must not fail elsewhere.
	m := line(func(s int) bool { return s == 4 }, func(s int) bool {
		if s < 4 {
			panic("not due")
		}
		return false
	})
	_, err := m.Explore(Options{})
	f, ok := errors.AsType[*Failure](err)
	if !ok || !errors.As(err, new(ProgressError)) {
		t.Fatal(err)
	}
	if _, err := m.Explore(Options{Schedule: Schedule(f.Path)}); !f.Matches(err) {
		t.Errorf("replay ended with %v", err)
	}
}

func TestResponseMatches(t *testing.T) {
	m := Machine[int]{Actors: 1, Offer: func(s, i int) (string, int) { return "loop", 1 }, Resume: func(s int, c Choice) int { return s }, Responses: []Response[int]{{"first", func(int) bool { return true }, func(int) bool { return false }}}}
	_, err := m.Explore(Options{})
	f, ok := errors.AsType[*Failure](err)
	if !ok {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second", ""} {
		m.Responses[0].Name = name
		for _, schedule := range []string{"", Schedule(f.Path)} {
			_, other := m.Explore(Options{Schedule: schedule})
			if other == nil || f.Matches(other) != (name == "first") {
				t.Errorf("response %q schedule %q: %v", name, schedule, other)
			}
		}
	}
	m.Eventually = m.Responses[0].Then
	m.Responses = nil
	_, other := m.Explore(Options{})
	if other == nil || f.Matches(other) {
		t.Error(other)
	}
}

func TestStutterWideChoice(t *testing.T) {
	offers := []alternative{{count: int(^uint(0) >> 1)}}
	if !(Options{Stutter: true}).canStutter(offers) {
		t.Fatal("no fairness obligation")
	}
}

func TestResponseTraceOnce(t *testing.T) {
	m := Machine[int]{Actors: 1, Offer: func(s int, _ int) (string, int) { return "run", 1 - s }, Resume: func(s int, c Choice) int { return s + 1 },
		Responses: []Response[int]{{"never", func(int) bool { return true }, func(int) bool { return false }}}}
	for _, workers := range []int{1, 2} {
		var traces int
		st, err := m.Explore(Options{Workers: workers, Trace: func([]Choice) { traces++ }})
		if !has[ProgressError](err) || st.Runs != 1 || traces != 1 {
			t.Errorf("%d workers: %d traces, %+v, %v", workers, traces, st, err)
		}
	}
}

// A pending response visits 2 on 0,1,2,3. The other branch reaches 2
// without a pending response. Both must still evaluate the trigger.
func TestResponseMergedTrigger(t *testing.T) {
	for _, direct := range []int{0, 1} {
		m := Machine[int]{Actors: 1,
			Offer: func(s, _ int) (string, int) {
				return "move", [4]int{2, 1, 1, 0}[s]
			},
			Resume: func(s int, c Choice) int {
				if s == 0 && c.Variant == direct {
					return 2
				}
				return s + 1
			},
			Responses: []Response[int]{{Name: "r", When: func(s int) bool {
				if s == 2 {
					panic("trigger")
				}
				return s == 1
			}, Then: func(s int) bool { return s == 3 }}},
		}
		_, err := m.Explore(Options{})
		failsLike(t, "search", m, Options{}, err, "trigger")
		for _, path := range []string{"0,0", "0.1,0"} {
			_, err := m.Explore(Options{Schedule: path})
			if !has[*panicFailure](err) {
				t.Errorf("direct variant %d, replay %s: %v", direct, path, err)
			}
		}
	}
}
