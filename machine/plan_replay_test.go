package machine

import (
	"errors"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/search"
	"github.com/loov/schedtest/native"
)

// twoWriters gives each of two actors two writes so schedules can differ in
// preemption count.
func twoWriters() Machine[[2]int] {
	return Machine[[2]int]{Actors: 2,
		Offer: func(s [2]int, i int) (string, int) {
			if s[i] < 2 {
				return "write", 1
			}
			return "", 0
		},
		Resume: func(s [2]int, c Choice) [2]int { s[c.Actor]++; return s }}
}

// writersPlan runs twoWriters as goroutines too.
func writersPlan() Plan[[2]int] {
	return Plan[[2]int]{Machine: twoWriters(), Setup: func(r *native.Scheduler, s [2]int, check func([2]int) error) {
		for i := range s {
			r.Go(func(a *native.Actor) {
				for s[i] < 2 && a.Step("write") {
					s[i]++
				}
			})
		}
		r.State = func(st *native.State) { st.Add("s", s) }
		if check != nil {
			r.Check = func() error { return check(s) }
		}
	}}
}

// TestPlanReplayCallbacks checks that the goroutines of a plan fail on the
// same callback as the search of its machine.
func TestPlanReplayCallbacks(t *testing.T) {
	bad := errors.New("bad")
	for name, change := range map[string]func(*Machine[[2]int]){
		"none":  func(*Machine[[2]int]) {},
		"check": func(m *Machine[[2]int]) { m.Check = func(s [2]int) error { return when(s == [2]int{1, 2}, bad) } },
		"transition": func(m *Machine[[2]int]) {
			m.CheckTransition = func(a [2]int, c Choice, b [2]int) error {
				return when(a == [2]int{1, 1} && c.Actor == 1 && c.Label == "write" && b == [2]int{1, 2}, bad)
			}
		},
		"holding transition": func(m *Machine[[2]int]) {
			m.CheckTransition = func(a [2]int, c Choice, b [2]int) error {
				a[c.Actor]++
				return when(a != b, bad)
			}
		},
		"check before transition": func(m *Machine[[2]int]) {
			m.Check = func(s [2]int) error { return when(s == [2]int{1, 2}, Violation("check")) }
			m.CheckTransition = func(_ [2]int, _ Choice, b [2]int) error { return when(b == [2]int{1, 2}, bad) }
		},
		"terminal": func(m *Machine[[2]int]) { m.Terminal = func(s [2]int) error { return when(s == [2]int{2, 2}, bad) } },
		"terminal deadlock": func(m *Machine[[2]int]) {
			m.Terminal = func(s [2]int) error { return when(s == [2]int{2, 2}, error(Deadlock(0))) }
		},
		"terminal before eventually": func(m *Machine[[2]int]) {
			m.Terminal = func(s [2]int) error { return bad }
			m.Eventually = func([2]int) bool { return false }
		},
		"eventually": func(m *Machine[[2]int]) { m.Eventually = func([2]int) bool { return false } },
		"eventually before terminal": func(m *Machine[[2]int]) {
			m.Terminal = func(s [2]int) error { return bad }
			m.Eventually = func(s [2]int) bool {
				if s == [2]int{2, 2} {
					panic("eventually")
				}
				return false
			}
		},
	} {
		p := writersPlan()
		change(&p.Machine)
		_, want := p.Explore(Options{})
		_, got := p.replay(t, Options{})
		if (want == nil) != (got == nil) {
			t.Errorf("%s: goroutines returned %v, want %v", name, got, want)
		} else if want != nil {
			f, _ := errors.AsType[*Failure](want)
			g, ok := errors.AsType[*Failure](got)
			if !ok || search.FailureSignature(g.Cause) != search.FailureSignature(f.Cause) && !search.SamePanic(g.Cause, f.Cause) {
				t.Errorf("%s: goroutines returned %v, want %v", name, got, want)
			}
		}
	}
}

// when returns err if bad holds.
func when(bad bool, err error) error {
	if bad {
		return err
	}
	return nil
}

// TestPlanReplayBlocked checks that Terminal decides whether a blocked actor
// is a failure, like in the search.
func TestPlanReplayBlocked(t *testing.T) {
	p := Plan[int]{Machine: Machine[int]{Actors: 1, Offer: func(int, int) (string, int) { return "wait", 0 }},
		Setup: func(r *native.Scheduler, _ int, check func(int) error) {
			r.Go(func(a *native.Actor) { a.Await("wait", func() int { return 0 }) })
		}}
	if _, err := p.replay(t, Options{}); !errors.Is(err, Deadlock(0)) {
		t.Errorf("no Terminal: %v", err)
	}
	p.Terminal = func(int) error { return Deadlock(0) }
	if _, err := p.replay(t, Options{}); !errors.Is(err, Deadlock(0)) {
		t.Errorf("deadlock: %v", err)
	}
	p.Terminal = func(int) error { return nil }
	if _, err := p.replay(t, Options{}); err != nil {
		t.Errorf("accepted wait: %v", err)
	}
}

// TestPlanReplayRefuses checks that a replay does not skip conditions that
// goroutines cannot check.
func TestPlanReplayRefuses(t *testing.T) {
	yes := func([2]int) bool { return true }
	p := writersPlan()
	p.Responses = []Response[[2]int]{}
	if _, err := p.replay(t, Options{}); err != nil {
		t.Errorf("empty Responses: %v", err)
	}
	p.Responses = []Response[[2]int]{{Name: "r", When: yes, Then: yes}}
	if _, err := p.replay(t, Options{}); err == nil {
		t.Error("skipped Responses")
	}
	for name, o := range map[string]Options{"weak": {WeakFair: true}, "actions": {FairActions: []Action{func(Choice) bool { return true }}}, "stutter": {Stutter: true}} {
		p := writersPlan()
		p.Eventually = yes
		if _, err := p.replay(t, o); err == nil {
			t.Errorf("%s: ignored", name)
		}
	}
}
func TestPlanReplayNamedDeadlock(t *testing.T) {
	cause := errors.Join(Deadlock(1), Violation("blocked"))
	p := Plan[int]{
		Machine: Machine[int]{Actors: 2, Offer: func(int, int) (string, int) { return "wait", 0 }, Terminal: func(int) error { return cause }},
		Setup: func(r *native.Scheduler, _ int, check func(int) error) {
			for _, name := range []string{"first", "second"} {
				r.Go(func(a *native.Actor) { a.Await(name, func() int { return 0 }) })
			}
		}}
	_, err := p.replay(t, Options{})
	if !errors.Is(err, cause) || !strings.Contains(err.Error(), "second") || errors.Is(err, Deadlock(0)) {
		t.Fatal(err)
	}
}
func TestPlanKeepsBefore(t *testing.T) {
	for _, transition := range []bool{false, true} {
		p := writersPlan()
		var before, checked int
		setup := p.Setup
		p.Setup = func(r *native.Scheduler, s [2]int, check func([2]int) error) {
			setup(r, s, check)
			r.Before = func(Choice) { before++ }
		}
		p.Check = func([2]int) error { checked++; return nil }
		if transition {
			p.CheckTransition = func([2]int, Choice, [2]int) error { return nil }
		}
		st := p.Replay(t, Options{Schedule: "0,1,1,0"})
		if before != 4 || checked != 4 {
			t.Fatal(transition, before, checked, st)
		}
	}
}
