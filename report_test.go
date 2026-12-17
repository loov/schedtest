package schedtest

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestSchedule round-trips a schedule containing a clock advance and a nonzero
// choice variant.
func TestSchedule(t *testing.T) {
	setup := func(r *Run) {
		r.AfterFunc("alarm", time.Second, func(a *Actor) { a.Choose("pick", 2) })
	}
	var path []Choice
	stats, err := search(t, setup, Options{Schedule: "@1s,0,0.1", Trace: func(p []Choice) { path = p }})
	if err != nil || !stats.Replayed || stats.Runs != 1 || Schedule(path) != "@1s,0,0.1" || stats.Complete {
		t.Fatal(stats, err, path)
	}
	for _, bad := range []string{"@0s", "0", "@1s,0,0.2", "@1s,0,0,1", "1.-1", "xyz"} {
		if _, err := search(t, setup, Options{Schedule: bad}); err == nil {
			t.Fatal(bad)
		}
	}
}

// TestFailure checks the path and diagnostic details of a failing transition.
func TestFailure(t *testing.T) {
	m := Machine[int]{Actors: 2,
		Offer: func(s, i int) (string, int) {
			if s&(1<<i) == 0 {
				return "pick", 1
			}
			return "", 0
		},
		Resume: func(s int, c Choice) int { return s | (1 << c.Actor) },
		Site:   func(s, i int) string { return "pick at source.go:17" },
		Check: func(s int) error {
			if s&2 != 0 {
				return Violation("source.go:20")
			}
			return nil
		},
	}
	stats, err := m.Explore(Options{})
	if stats.Steps != 2 || err == nil || !strings.Contains(err.Error(), "source.go:17") || !strings.Contains(err.Error(), "-schedtest.replay=1") {
		t.Fatal(stats, err)
	}
	if st, err := m.Explore(Options{Schedule: "1"}); st.Steps != 1 || err == nil || !strings.Contains(err.Error(), "source.go:20") {
		t.Fatal(st, err)
	}
}

// TestReplayDiagnostic checks that replay describes a failure at a clock step
// without blaming an actor.
func TestReplayDiagnostic(t *testing.T) {
	setup := func(r *Run) {
		s := Scenario{r}
		var ran bool
		s.Go("named", func(*Actor) { ran = true })
		r.AfterFunc("alarm", time.Second, func(a *Actor) {})
		r.Check = func() error {
			if !ran {
				return Violation("timer first")
			}
			return nil
		}
	}
	_, err := search(t, setup, Options{})
	if err == nil || strings.Contains(err.Error(), "named") {
		t.Fatal(err)
	}
	_, err = search(t, setup, Options{Schedule: "0,1"})
	if err == nil || !strings.Contains(err.Error(), "-schedtest.replay=0,1") {
		t.Fatal(err)
	}
}

// TestMinimizeInputs shrinks both dimensions of a failing machine input.
func TestMinimizeInputs(t *testing.T) {
	// input varies the number of actors and the initial counter value
	// independently.
	type input struct{ Actors, N int }
	candidates := func(c input) []input {
		return []input{{c.Actors - 1, c.N}, {c.Actors, c.N - 1}}
	}
	run := func(c input) error {
		m := Machine[int]{Actors: c.Actors, Initial: c.N,
			Offer: func(s int, id int) (string, int) {
				if s&(1<<(id+6)) == 0 {
					return "add", 1
				}
				return "", 0
			},
			Resume: func(s int, c Choice) int { return s | 1<<(c.Actor+6) },
			Check: func(s int) error {
				if s&192 == 192 && s&63 >= 3 {
					return Violation("same")
				}
				return nil
			}}
		_, err := m.Explore(Options{})
		return err
	}
	if small, err := MinimizeInputs(input{4, 8}, candidates, run); small != (input{2, 3}) || err == nil {
		t.Fatal(small, err)
	}
}

// TestReplayFlagSkipsSymmetryWalk checks that the replay flag follows concrete
// actors without entering the symmetry search.
func TestReplayFlagSkipsSymmetryWalk(t *testing.T) {
	previous := *replayFlag
	*replayFlag = "0,1"
	t.Cleanup(func() { *replayFlag = previous })

	m := twoWriters()
	m.Canonical = func(s [2]int) [2]int { return s }
	m.walkFactory = func(m Machine[[2]int]) Machine[[2]int] {
		t.Fatal("selected a symmetry walk for replay")
		return m
	}
	for schedule, steps := range map[string]int{"": 2, "1": 1} {
		stats, err := m.Explore(Options{Symmetry: true, Schedule: schedule})
		if err != nil || stats.Steps != steps || stats.Complete {
			t.Fatal(schedule, stats, err)
		}
	}
}

func TestReplayIsDistinctFromSampling(t *testing.T) {
	m := Machine[int]{Actors: 2, Offer: func(s, i int) (string, int) {
		if s == 0 {
			return "step", 1
		}
		return "", 0
	}, Resume: func(int, Choice) int { return 1 }}
	for _, tc := range []struct {
		opts               Options
		replayed, complete bool
	}{
		{Options{}, false, true},
		{Options{MaxRuns: 1}, false, false},
		{Options{Schedule: "0"}, true, false},
	} {
		stats, err := m.Explore(tc.opts)
		if err != nil || stats.Replayed != tc.replayed || stats.Complete != tc.complete {
			t.Fatal(tc.opts, stats, err)
		}
	}
}

func TestInitialReplay(t *testing.T) {
	setup := func(r *Run) {
		value := 0
		r.Go(func(a *Actor) { a.Await("wait", func() int { return 0 }) })
		r.State = func(s *State) { s.Int(value) }
		r.Nudge = func() { value++ }
		r.Blocked = func() error { return nil }
	}
	m := Machine[int]{Actors: 1, Offer: func(int, int) (string, int) { return "blocked", 0 },
		Resume: func(s int, c Choice) int { return 1 }, Terminal: func(s int) error { return Deadlock(0) }}
	for _, schedule := range []string{"", "[]"} {
		var traced string
		opts := Options{Schedule: schedule, Trace: func(p []Choice) { traced = Schedule(p) }}
		_, err := search(t, setup, opts)
		if !errors.Is(err, errLostWakeup) || traced != "[]" {
			t.Fatal(schedule, traced, err)
		}
		traced = ""
		_, err = m.Explore(opts)
		f, ok := errors.AsType[*Failure](err)
		if !ok || traced != "[]" || Schedule(f.Reproducer()) != "[]" || !strings.Contains(err.Error(), "-schedtest.replay='[]'") {
			t.Fatal(schedule, traced, err)
		}
	}
}
