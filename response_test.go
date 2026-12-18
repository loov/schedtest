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
