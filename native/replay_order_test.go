package native

import (
	"errors"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
)

func TestTraceAtMergedLimit(t *testing.T) {
	m := search.Machine[int]{Actors: 1, Offer: func(int, int) (string, int) { return "loop", 1 }, Resume: func(s int, _ Choice) int { return s }}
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
				if limit == 2 && !search.Has[PathLimit](err) || limit == 3 && !search.Has[*PanicFailure](err) {
					t.Errorf("native %v, limit %d, schedule %q: %v", native, limit, schedule, err)
				}
			}
		}
	}
}

// A final history check must preserve the scenario's own terminal
// check, including a terminal callback that accepts a blocked actor.
func TestReplayRouteTerminal(t *testing.T) {
	route := []Choice{{Actor: 0, Label: "act"}}
	for _, tc := range []struct {
		name             string
		terminal, finish error
		blocked          bool
	}{
		{"pass", nil, nil, false},
		{"terminal", Violation("terminal"), nil, false},
		{"finish", nil, Violation("finish"), false},
		{"both", Violation("terminal"), Violation("finish"), false},
		{"blocked", nil, Violation("finish"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls string
			r, err := ReplayRoute(t, func(s *Scenario) {
				s.Go("act", func(a *Actor) {
					if tc.blocked {
						a.Await("wait", func() int { return 0 })
					}
				})
				s.Terminal = func() error { calls += "T"; return tc.terminal }
			}, route, func() error { calls += "F"; return tc.finish })
			want, order := tc.terminal, "T"
			if want == nil && !tc.blocked {
				want, order = tc.finish, "TF"
			}
			if err != nil || calls != order || r.Terminal != (tc.terminal == nil && want != nil) || !errors.Is(r.Failure, want) {
				t.Fatalf("calls %q, replay %+v, error %v", calls, r, err)
			}
		})
	}
}

// A clock-only path snapshots its first state before advancing time.
// A panic there leaves an empty trace but needs the pending clock choice
// to reach the same snapshot on replay.
func TestReplayClockSnapshot(t *testing.T) {
	setup := func(s *Scheduler) {
		s.Delay = func() time.Duration { return time.Second }
		s.State = func(*State) { panic("initial snapshot") }
	}
	for _, opts := range []Options{{}, {Exact: true}, {Schedule: "@1s"}} {
		st, err := ExploreScheduler(t, setup, opts)
		f, ok := errors.AsType[*Failure](err)
		if !ok || !search.Has[*PanicFailure](err) || len(f.Path) != 0 || st.Steps != 0 {
			t.Fatalf("stats %+v, error %v", st, err)
		}
		opts.Schedule = Schedule(f.Reproducer())
		_, err = ExploreScheduler(t, setup, opts)
		replay, ok := errors.AsType[*Failure](err)
		if !ok || !f.Matches(replay) {
			t.Errorf("schedule %q lost the snapshot panic: %v", opts.Schedule, err)
		}
	}
}

// One branch reaches target in one step and the other takes two. A
// search that merges the second visit can still fail while stopping
// the actor. Replay checks the step limit before running that cleanup.
func TestCleanupAtMergedLimit(t *testing.T) {
	for _, actor := range []bool{false, true} {
		setup := func(s *Scheduler) {
			atTarget := false
			s.State = func(st *State) { st.Bool(atTarget) }
			fail := func() {
				if atTarget {
					panic("cleanup")
				}
			}
			if !actor {
				s.Stop = fail
			}
			s.Go(func(a *Actor) {
				if actor {
					defer fail()
				}
				first := a.Choose("one", 2)
				if first < 0 || first == 1 && a.Choose("two", 2) != 1 {
					return
				}
				atTarget = true
				if a.Step("target") {
					atTarget = false
				}
			})
		}
		for _, limit := range []int{2, 3} {
			for _, route := range []string{"", "0.1,0.1"} {
				_, err := ExploreScheduler(t, setup, Options{Schedule: route, MaxSteps: limit})
				if limit == 2 && !search.Has[PathLimit](err) || limit == 3 && !search.Has[*PanicFailure](err) {
					t.Errorf("actor %v limit %d schedule %q: %.100v", actor, limit, route, err)
				}
			}
		}
	}
}
