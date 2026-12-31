package native

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest/internal/search"
)

// TestInterleavings compares the explored schedules and cleanup calls with the
// expected interleavings.
func TestInterleavings(t *testing.T) {
	var paths []string
	var stops int
	stats := Search(t, func(r *Scheduler) {
		path := ""
		r.Go(func(a *Actor) {
			switch a.Choose("write", 2) {
			case 0:
				path += "a"
			case 1:
				path += "b"
			default:
				return
			}
			if a.Step("close") {
				path += "c"
			}
		})
		r.Go(func(a *Actor) {
			if a.Step("read") {
				path += "r"
			}
		})
		r.Stop = func() {
			paths = append(paths, path)
			stops++
		}
	}, Options{})
	want := []string{"acr", "arc", "bcr", "brc", "rac", "rbc"}
	if !reflect.DeepEqual(paths, want) || stops != len(want) || stats != (Stats{Runs: 6, Steps: 18, Complete: true}) {
		t.Fatalf("paths %v, stops %d, stats %+v", paths, stops, stats)
	}
}

// TestPruning checks that revisiting a state still lets replay reach the next
// unexplored choice.
func TestPruning(t *testing.T) {
	// Both alternatives of the first step lead to the same state.
	// Replaying it must still reach the second alternative of step two.
	var paths [][]Choice
	var exited int
	stats := Search(t, func(r *Scheduler) {
		var n int
		r.Go(func(a *Actor) {
			defer func() { exited++ }()
			if a.Choose("start", 2) < 0 {
				return
			}
			n = a.Choose("finish", 2)
		})
		r.State = func(s *State) { s.Add("n", n) }
	}, Options{Trace: func(path []Choice) { paths = append(paths, path) }})
	if stats != (Stats{Runs: 3, States: 3, Steps: 5, Complete: true}) || exited != 3 {
		t.Fatalf("stats %+v, exited %d", stats, exited)
	}
	if got := fmt.Sprint(paths); got != "[[0:start/0 0:finish/0] [0:start/0 0:finish/1] [0:start/1]]" {
		t.Fatal(got)
	}
}

// TestLimits distinguishes a truncated search from one that finishes exactly
// at the run limit.
func TestLimits(t *testing.T) {
	setup := func(r *Scheduler) {
		r.Go(func(a *Actor) { a.Choose("flip", 2) })
	}
	for _, limit := range []int{1, 2} {
		stats := Search(t, setup, Options{MaxRuns: limit, MaxSteps: 1})
		if stats.Complete != (limit == 2) || stats.Runs != limit {
			t.Fatal(stats)
		}
	}
}

// TestFakeTime checks the schedules in which a timer fires or the actor stops
// it first.
func TestFakeTime(t *testing.T) {
	var paths [][]Choice
	Search(t, func(r *Scheduler) {
		var fired atomic.Bool
		timer := time.AfterFunc(time.Hour, func() { fired.Store(true) })
		r.Delay = func() time.Duration {
			if !fired.Load() {
				return time.Hour
			}
			return 0
		}
		r.Go(func(a *Actor) {
			if a.Step("stop") {
				timer.Stop()
				fired.Store(true)
			}
		})
	}, Options{Trace: func(path []Choice) { paths = append(paths, path) }})
	if got := fmt.Sprint(paths); got != "[[0:stop/0] [elapse 1h0m0s 0:stop/0]]" {
		t.Fatal(got)
	}
}

// TestAllowedWait checks that an allowed blocked actor can exit during
// cleanup.
func TestAllowedWait(t *testing.T) {
	var blocked, exited bool
	Search(t, func(r *Scheduler) {
		done := make(chan struct{})
		r.Go(func(a *Actor) {
			if a.Step("wait") {
				<-done
				exited = true
			}
		})
		r.Blocked = func() error { blocked = true; return nil }
		r.Stop = func() { close(done) }
	}, Options{})
	if !blocked || !exited {
		t.Fatalf("blocked %v, exited %v", blocked, exited)
	}
}

// TestFailures checks how the scheduler reports failed checks and blocked
// actors.
func TestFailures(t *testing.T) {
	for _, tc := range []struct {
		want  string
		setup func(*Scheduler)
	}{
		{"path 2: bad write\nsteps: 0:write/1", func(r *Scheduler) {
			var value int
			r.Go(func(a *Actor) { value = a.Choose("write", 2) })
			r.Check = func() error {
				if value == 1 {
					return errors.New("bad write")
				}
				return nil
			}
		}},
		{"longer than 3 steps", func(r *Scheduler) {
			r.Go(func(a *Actor) {
				for a.Step("again") {
				}
			})
		}},
		{`deadlock: actor 0 is blocked in a native wait after "wait"`, func(r *Scheduler) {
			stop := make(chan struct{})
			r.Go(func(a *Actor) {
				if a.Step("wait") {
					<-stop
				}
			})
			r.Stop = func() { close(stop) }
		}},
		{`deadlock: actor 0 is blocked at "reacquire c"`, func(r *Scheduler) {
			m := r.NewMutex("m")
			c := m.NewCond("c")
			r.Go(func(a *Actor) {
				m.Lock(a)
				c.Wait(a)
			})
		}},
		{"lost wakeup", func(r *Scheduler) {
			wake := make(chan struct{}, 1)
			r.Go(func(a *Actor) {
				if a.Step("wait") {
					<-wake
				}
			})
			r.Nudge = func() { wake <- struct{}{} }
			r.State = func(*State) {}
			r.Stop = func() { close(wake) }
		}},
		{"livelock", func(r *Scheduler) {
			r.Delay = func() time.Duration { return time.Second }
			r.State = func(*State) {}
		}},
	} {
		t.Run(tc.want, func(t *testing.T) {
			_, err := searchPaths(t, tc.setup, Options{MaxSteps: 3})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// TestSleepingActor checks that logical time can wake an actor after it starts
// sleeping.
func TestSleepingActor(t *testing.T) {
	awake := 0
	stats := Search(t, func(r *Scheduler) {
		var sleeping atomic.Bool
		r.Go(func(a *Actor) {
			if a.Step("start") {
				sleeping.Store(true)
				time.Sleep(time.Second)
				sleeping.Store(false)
				if a.Step("awake") {
					awake++
				}
			}
		})
		r.Delay = func() time.Duration {
			if sleeping.Load() {
				return time.Second
			}
			return 0
		}
		r.State = func(s *State) { s.Add("sleeping", sleeping.Load()) }
	}, Options{})
	if awake != 1 || !stats.Complete || stats.Steps != 3 {
		t.Fatal(awake, stats)
	}
}

// TestTimerCycleAfterActor detects a repeating timer after the actor that
// armed it has exited.
func TestTimerCycleAfterActor(t *testing.T) {
	_, err := searchPaths(t, func(r *Scheduler) {
		armed := false
		r.Go(func(a *Actor) {
			if a.Step("start") {
				armed = true
			}
		})
		r.Delay = func() time.Duration {
			if armed {
				return time.Second
			}
			return 0
		}
		r.State = func(s *State) { s.Add("armed", armed) }
	}, Options{})
	if err == nil || !strings.Contains(err.Error(), "livelock") {
		t.Fatal(err)
	}
}

// TestDivergentStateWithIdenticalOffers checks that replay detects a changed
// state even when the choices still match.
func TestDivergentStateWithIdenticalOffers(t *testing.T) {
	n := 0
	_, err := searchPaths(t, func(r *Scheduler) {
		n++
		r.Go(func(a *Actor) {
			if a.Step("start") {
				a.Choose("pick", 2)
			}
		})
		r.State = func(s *State) { s.Add("unstable", n) }
	}, Options{})
	if err == nil || !strings.Contains(err.Error(), "replay diverged") {
		t.Fatal(err)
	}
	requireMultipleRuns(t, err)
}

// TestProbeOnce checks that a blocked run invokes the wakeup probe once.
func TestProbeOnce(t *testing.T) {
	probes := 0
	Search(t, func(r *Scheduler) {
		stop := make(chan struct{})
		r.Go(func(a *Actor) {
			if a.Step("wait") {
				<-stop
			}
		})
		r.State = func(*State) {}
		r.Nudge = func() { probes++ }
		r.Blocked = func() error { return nil }
		r.Stop = func() { close(stop) }
	}, Options{})
	if probes != 1 {
		t.Fatal(probes)
	}
}

// TestWideChoice explores just the first two alternatives of a billion-way
// choice.
func TestWideChoice(t *testing.T) {
	var got []int
	Search(t, func(r *Scheduler) {
		r.Go(func(a *Actor) { got = append(got, a.Choose("wide", 1<<30)) })
	}, Options{MaxRuns: 2})
	if fmt.Sprint(got) != "[0 1]" {
		t.Fatal(got)
	}
}

// TestPanicIncludesSchedule checks that a panic report identifies the variant
// that triggered it.
func TestPanicIncludesSchedule(t *testing.T) {
	_, err := searchPaths(t, func(r *Scheduler) {
		r.Go(func(a *Actor) {
			if a.Choose("pick", 2) == 1 {
				panic("boom")
			}
		})
	}, Options{})
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "0:pick/1") {
		t.Fatal(err)
	}
}

// TestSetupPanic checks that setup panics are reported and cleanup runs once.
func TestSetupPanic(t *testing.T) {
	stopped := 0
	_, err := searchPaths(t, func(r *Scheduler) {
		r.Stop = func() { stopped++ }
		panic("setup failed")
	}, Options{})
	if err == nil || !strings.Contains(err.Error(), "setup failed") || stopped != 1 {
		t.Fatal(err, stopped)
	}
}

// TestWakeState distinguishes a nudge that advances the observed state from
// one that only changes scratch data.
func TestWakeState(t *testing.T) {
	for _, progress := range []bool{false, true} {
		var profile Profile
		st, err := searchPaths(t, func(r *Scheduler) {
			var scratch, value int
			r.Go(func(a *Actor) { a.Step("probe") })
			r.State = func(s *State) { s.Int(scratch); s.Int(value) }
			r.WakeState = func(s *State) { s.Int(value) }
			r.Nudge = func() {
				scratch++
				if progress {
					value++
				}
			}
		}, Options{Exact: true, Profile: &profile})
		// Two wake encodings and one search key per successful step.
		if !progress && profile.Snapshots != 3*st.Steps {
			t.Errorf("%d snapshots for %d steps", profile.Snapshots, st.Steps)
		}
		if progress && (err == nil || !strings.Contains(err.Error(), "lost wakeup")) || !progress && err != nil {
			t.Fatalf("progress=%t: %v", progress, err)
		}
	}
}

// TestEqualLabelsAtDifferentSites checks that two steps with the same label
// at different lines stay distinct states, so the second one still runs.
func TestEqualLabelsAtDifferentSites(t *testing.T) {
	for _, scenario := range []bool{false, true} {
		var err error
		if scenario {
			_, err = Explore(t, func(s *Scenario) {
				done := false
				s.Go("a", func(a *Actor) {
					a.Step("tick")
					a.Step("tick")
					done = true
				})
				s.Check = func() error {
					if done {
						return errors.New("reached")
					}
					return nil
				}
				s.State = func(st *State) { st.Add("done", done) }
			}, Options{})
		} else {
			_, err = searchPaths(t, func(r *Scheduler) {
				done := false
				r.Go(func(a *Actor) {
					a.Step("tick")
					a.Step("tick")
					if a.Step("tick") {
						done = true
					}
				})
				r.Check = func() error {
					if done {
						return errors.New("reached")
					}
					return nil
				}
				r.State = func(st *State) { st.Add("done", done) }
			}, Options{})
		}
		if err == nil || !strings.Contains(err.Error(), "reached") {
			t.Fatalf("scenario=%t: %v", scenario, err)
		}
	}
}

// TestBlockedWithoutStop checks that a goroutine left blocked at the end of
// a passing path produces a schedtest error naming Scheduler.Stop instead of a
// synctest panic.
func TestBlockedWithoutStop(t *testing.T) {
	for _, helper := range []bool{false, true} {
		_, err := searchPaths(t, func(r *Scheduler) {
			never := make(chan struct{})
			r.Go(func(a *Actor) {
				if !a.Step("wait") {
					return
				}
				if helper {
					go func() { <-never }()
				} else {
					<-never
				}
			})
			r.Blocked = func() error { return nil }
		}, Options{})
		if err == nil || !strings.Contains(err.Error(), "Scheduler.Stop") || !strings.Contains(err.Error(), "0:wait") ||
			!helper && !strings.Contains(err.Error(), `native wait after "wait"`) {
			t.Fatalf("helper=%t: %v", helper, err)
		}
	}
}

// TestStepAfterStop checks that an actor ignoring a false Step result exits
// at its next step instead of spinning during teardown.
func TestStepAfterStop(t *testing.T) {
	exited := false
	_, err := searchPaths(t, func(r *Scheduler) {
		r.Go(func(a *Actor) {
			defer func() { exited = true }()
			for {
				a.Step("spin")
			}
		})
	}, Options{MaxSteps: 3})
	if err == nil || !strings.Contains(err.Error(), "longer than 3 steps") || !exited {
		t.Fatal(err, exited)
	}
}

// TestNativeRejectsMachineOptions checks that options only a value machine
// can honor fail instead of being ignored.
func TestNativeRejectsMachineOptions(t *testing.T) {
	for name, opts := range map[string]Options{
		"stutter":  {Stutter: true},
		"cover":    {OnCover: func(Witness) {}},
		"storage":  {Storage: func(StorageStats) {}},
		"auto":     {Auto: true},
		"expected": {ExpectedStates: -1},
	} {
		_, err := searchPaths(t, func(r *Scheduler) {
			r.Go(func(a *Actor) { a.Step("step") })
		}, opts)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestCoverageCountsNewSteps checks that replaying a prefix does not count
// its choices again. Otherwise the third path would try x/1 twice.
func TestCoverageCountsNewSteps(t *testing.T) {
	var paths []string
	Search(t, func(r *Scheduler) {
		r.Go(func(a *Actor) {
			a.Choose("x", 2)
			a.Choose("x", 2)
		})
	}, Options{Coverage: true, Trace: func(path []Choice) { paths = append(paths, fmt.Sprint(path)) }})
	if got := strings.Join(paths, " "); got != "[0:x/0 0:x/1] [0:x/0 0:x/0] [0:x/1 0:x/0] [0:x/1 0:x/1]" {
		t.Fatal(got)
	}
}

// TestBoundedStates checks that a preemption bound counts each state once,
// although it records a cost per state and last actor.
func TestBoundedStates(t *testing.T) {
	bound := 5
	for _, opts := range []Options{{}, {PreemptionBound: &bound}} {
		stats := Search(t, func(r *Scheduler) {
			for range 2 {
				r.Go(func(a *Actor) { a.Step("step") })
			}
			r.State = func(*State) {}
		}, opts)
		if stats.States != 3 {
			t.Fatalf("bound=%v: %+v", opts.PreemptionBound != nil, stats)
		}
	}
}
func TestAwaitNil(t *testing.T) {
	_, err := searchPaths(t, func(r *Scheduler) {
		r.Go(func(a *Actor) { a.Await("wait", nil) })
	}, Options{})
	if p, ok := search.Find[*PanicFailure](err); !ok || search.ModelFailure(p) {
		t.Fatal(err)
	}
}
func TestNativeTraceFailure(t *testing.T) {
	for _, tc := range []struct{ fail, panicTrace bool }{{true, false}, {true, true}, {false, true}} {
		_, err := Explore(t, func(s *Scenario) {
			s.Go("actor", func(a *Actor) {
				if tc.fail {
					a.Fatal("original")
				}
			})
		}, Options{Trace: func(path []Choice) {
			path[0].Actor = 9
			if tc.panicTrace {
				panic("trace")
			}
		}})
		f, ok := errors.AsType[*Failure](err)
		if !ok || len(f.Path) != 1 || f.Path[0].Actor != 0 || len(f.Events) != 1 || f.Events[0].Choice.Actor != 0 {
			t.Fatal(err)
		}
		if search.Has[Violation](err) != tc.fail || !tc.fail && !strings.Contains(err.Error(), "trace") {
			t.Fatal(err)
		}
	}
}
func TestNativeProgressStates(t *testing.T) {
	for _, opts := range []Options{{}, {Exhaustive: true}, {Schedule: "0,0"}, {Exact: true}} {
		for _, target := range []int{0, 2, 3} {
			stats, err := Explore(t, func(s *Scenario) {
				n := 0
				s.State = func(st *State) { st.Int(n) }
				s.Eventually(func() bool { return n == target })
				s.Go("actor", func(a *Actor) { n++; a.Step("step"); n++ })
			}, opts)
			if stats.States != 2 || (target == 3) != search.Has[ProgressError](err) {
				t.Errorf("target %d: %+v %v", target, stats, err)
			}
		}
	}
}

// A long sequence of distinct clock-only states can return directly
// to the initial state, before pruning has ever seen that state.
func TestLongTimerCycle(t *testing.T) {
	const period = 257
	st, err := searchPaths(t, func(r *Scheduler) {
		var n int
		r.Delay = func() time.Duration { return time.Second }
		r.Before = func(Choice) { n = (n + 1) % period }
		r.State = func(s *State) { s.Int(n) }
	}, Options{MaxSteps: period + 1})
	if err == nil || !strings.Contains(err.Error(), "livelock") || st.Steps != period {
		t.Fatal(st, err)
	}
}
func TestIdleProgress(t *testing.T) {
	for _, held := range []bool{false, true} {
		_, err := searchPaths(t, func(r *Scheduler) {
			r.Delay = func() time.Duration { return time.Second }
			r.State = func(s *State) { s.Int(1) }
			r.Progress = func() bool { return held }
		}, Options{})
		f, ok := search.Find[*Failure](err)
		if !ok || search.Has[ProgressError](err) == held || f.Matches(err) == held {
			t.Errorf("held %t: %v", held, err)
		}
	}
}
func TestIterativeNativeValidation(t *testing.T) {
	for _, limit := range []time.Duration{time.Nanosecond, time.Second} {
		_, err := searchPaths(t, func(*Scheduler) {}, Options{Auto: true, Iterative: true, PreemptionBound: new(int), TimeLimit: limit})
		if err == nil || !strings.Contains(err.Error(), "Auto") {
			t.Errorf("%s: %v", limit, err)
		}
	}
}
func TestAwaitReady(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		for _, polled := range []bool{false, true} {
			_, err := Explore(t, func(s *Scenario) {
				s.Blocked = func() error { return nil }
				var other *Actor
				wait := func(a *Actor) {
					a.Await("if ready", func() int {
						if other.Ready() {
							return 1
						}
						return 0
					})
					a.Fatal("selected")
				}
				if !reverse {
					s.Scheduler.Go(wait)
				}
				other = s.Scheduler.Go(func(a *Actor) {
					if polled {
						a.Await("once", func() int { return 1 })
					} else {
						a.Step("once")
					}
				})
				if reverse {
					s.Scheduler.Go(wait)
				}
			}, Options{})
			if !search.Has[Violation](err) {
				t.Errorf("reverse %t, polled %t: %v", reverse, polled, err)
			}
		}
	}
}
func TestAwaitReadyCycle(t *testing.T) {
	_, err := searchPaths(t, func(r *Scheduler) {
		var actors [2]*Actor
		for i := range actors {
			actors[i] = r.Go(func(a *Actor) {
				a.Await("wait", func() int {
					if actors[1-i].Ready() {
						return 1
					}
					return 0
				})
			})
		}
	}, Options{})
	if p, ok := search.Find[*PanicFailure](err); !ok || search.ModelFailure(p) {
		t.Fatal(err)
	}
}
func TestInitialReadiness(t *testing.T) {
	for _, state := range []bool{false, true} {
		for _, ready := range []bool{false, true} {
			_, err := Explore(t, func(s *Scenario) {
				done := false
				a := s.Scheduler.Go(func(a *Actor) { done = a.Step("once") })
				if state {
					s.State = func(st *State) { st.Bool(done) }
				}
				s.Eventually(func() bool { return !done && a.Ready() == ready })
			}, Options{})
			if ready && err != nil || !ready && !search.Has[ProgressError](err) {
				t.Errorf("state %t, ready %t: %v", state, ready, err)
			}
		}
	}
}

// Fatal records the assertion before Goexit runs the actor's defers.
// A defer that needs Stop must not turn it into a deadlock.
func TestFatalBeforeBlockedDefer(t *testing.T) {
	for _, fail := range []func(*Actor){
		func(a *Actor) { a.Fatal("original") },
		func(a *Actor) { a.Fatalf("%s", "original") },
		nil,
	} {
		_, err := searchPaths(t, func(r *Scheduler) {
			cleanup := make(chan struct{})
			r.Stop = func() { close(cleanup) }
			r.Go(func(a *Actor) {
				a.Step("fail")
				defer func() { <-cleanup }()
				if fail != nil {
					fail(a)
				}
			})
		}, Options{})
		if fail == nil {
			if !search.Has[Deadlock](err) {
				t.Errorf("expected deadlock on ordinary return, got %v", err)
			}
		} else if v, ok := search.Find[Violation](err); !ok || v != "original" {
			t.Errorf("lost assertion: %v", err)
		}
	}
}
func requireMultipleRuns(t *testing.T, err error) {
	t.Helper()
	f, ok := errors.AsType[*Failure](err)
	if !ok || f.Run < 2 || f.Path == nil {
		t.Fatalf("expected a failure comparing two paths: %v", err)
	}
	if _, e := f.ReplayOptions(); e == nil || f.Reproducer() != nil || strings.Contains(f.Error(), "-schedtest.replay") {
		t.Errorf("advertised a single schedule for %v", err)
	}
}
func TestDivergentChoices(t *testing.T) {
	run := 0
	_, err := searchPaths(t, func(r *Scheduler) {
		run++
		r.Go(func(a *Actor) { a.Choose(fmt.Sprint(run), 2) })
	}, Options{})
	if err == nil || !strings.Contains(err.Error(), "replay diverged") {
		t.Fatal(err)
	}
	requireMultipleRuns(t, err)
}

// A shorter prefix can strand the receiver even when both actors
// finished on the failing path. Panic and returned errors need the
// same cleanup check before attempting a retry.
func TestMinimizeNativeWait(t *testing.T) {
	for _, tt := range []struct {
		name         string
		panics, stop bool
	}{
		{"invariant", true, false},
		{"violation", false, false},
		{"cleanup", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setups := 0
			stats, err := Explore(t, func(s *Scenario) {
				setups++
				ch := make(chan struct{})
				done := false
				s.Go("recv", func(*Actor) { <-ch; done = true })
				s.Go("close", func(*Actor) { close(ch) })
				if tt.stop {
					s.Stop = func() {
						select {
						case <-ch:
						default:
							close(ch)
						}
					}
				}
				s.Invariant(func() bool {
					if done && tt.panics {
						panic("failed after wakeup")
					}
					return !done
				})
			}, Options{})
			if err == nil || stats.Runs != 1 || (setups > 1) != tt.stop {
				t.Fatalf("runs %d, setups %d, error %v", stats.Runs, setups, err)
			}
		})
	}
}
