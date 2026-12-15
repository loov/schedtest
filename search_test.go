package schedtest

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestInterleavings(t *testing.T) {
	var paths []string
	var stops int
	stats := Search(t, Options{}, func(r *Run) {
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
	})
	want := []string{"acr", "arc", "bcr", "brc", "rac", "rbc"}
	if !reflect.DeepEqual(paths, want) || stops != len(want) || stats != (Stats{Runs: 6, Steps: 18, Complete: true}) {
		t.Fatalf("paths %v, stops %d, stats %+v", paths, stops, stats)
	}
}

func TestPruning(t *testing.T) {
	// Both alternatives of the first step lead to the same state.
	// Replaying it must still reach the second alternative of step two.
	var paths [][]Choice
	var exited int
	stats := Search(t, Options{Trace: func(path []Choice) { paths = append(paths, path) }}, func(r *Run) {
		var n int
		r.Go(func(a *Actor) {
			defer func() { exited++ }()
			if a.Choose("start", 2) < 0 {
				return
			}
			n = a.Choose("finish", 2)
		})
		r.State = func(s *State) { s.Add("n", n) }
	})
	if stats != (Stats{Runs: 3, States: 3, Steps: 5, Complete: true}) || exited != 3 {
		t.Fatalf("stats %+v, exited %d", stats, exited)
	}
	if got := fmt.Sprint(paths); got != "[[0:start/0 0:finish/0] [0:start/0 0:finish/1] [0:start/1]]" {
		t.Fatal(got)
	}
}

func TestLimits(t *testing.T) {
	setup := func(r *Run) {
		r.Go(func(a *Actor) { a.Choose("flip", 2) })
	}
	for _, limit := range []int{1, 2} {
		stats := Search(t, Options{MaxRuns: limit, MaxSteps: 1}, setup)
		if stats.Complete != (limit == 2) || stats.Runs != limit {
			t.Fatal(stats)
		}
	}
}

func TestFakeTime(t *testing.T) {
	var paths [][]Choice
	Search(t, Options{Trace: func(path []Choice) { paths = append(paths, path) }}, func(r *Run) {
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
	})
	if got := fmt.Sprint(paths); got != "[[0:stop/0] [elapse 1h0m0s 0:stop/0]]" {
		t.Fatal(got)
	}
}

func TestAllowedWait(t *testing.T) {
	var blocked, exited bool
	Search(t, Options{}, func(r *Run) {
		done := make(chan struct{})
		r.Go(func(a *Actor) {
			if a.Step("wait") {
				<-done
				exited = true
			}
		})
		r.Blocked = func() error { blocked = true; return nil }
		r.Stop = func() { close(done) }
	})
	if !blocked || !exited {
		t.Fatalf("blocked %v, exited %v", blocked, exited)
	}
}

func TestFailures(t *testing.T) {
	run := 0
	for _, tc := range []struct {
		want  string
		setup func(*Run)
	}{
		{"path 2: bad write\nsteps: 0:write/1", func(r *Run) {
			var value int
			r.Go(func(a *Actor) { value = a.Choose("write", 2) })
			r.Check = func() error {
				if value == 1 {
					return errors.New("bad write")
				}
				return nil
			}
		}},
		{"replay diverged", func(r *Run) {
			run++
			r.Go(func(a *Actor) { a.Choose(fmt.Sprint(run), 2) })
		}},
		{"longer than 3 steps", func(r *Run) {
			r.Go(func(a *Actor) {
				for a.Step("again") {
				}
			})
		}},
		{"deadlock", func(r *Run) {
			stop := make(chan struct{})
			r.Go(func(a *Actor) {
				if a.Step("wait") {
					<-stop
				}
			})
			r.Stop = func() { close(stop) }
		}},
		{"lost wakeup", func(r *Run) {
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
		{"livelock", func(r *Run) {
			r.Delay = func() time.Duration { return time.Second }
			r.State = func(*State) {}
		}},
	} {
		t.Run(tc.want, func(t *testing.T) {
			_, err := search(t, Options{MaxSteps: 3}, tc.setup)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSleepingActor(t *testing.T) {
	Search(t, Options{}, func(r *Run) {
		var sleeping atomic.Bool
		r.Go(func(a *Actor) {
			if a.Step("start") {
				sleeping.Store(true)
				time.Sleep(time.Second)
				sleeping.Store(false)
				a.Step("awake")
			}
		})
		r.Delay = func() time.Duration {
			if sleeping.Load() {
				return time.Second
			}
			return 0
		}
		r.State = func(s *State) { s.Add("sleeping", sleeping.Load()) }
	})
}

func TestTimerCycleAfterActor(t *testing.T) {
	_, err := search(t, Options{}, func(r *Run) {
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
	})
	if err == nil || !strings.Contains(err.Error(), "livelock") {
		t.Fatal(err)
	}
}

func TestDivergentStateWithIdenticalOffers(t *testing.T) {
	n := 0
	_, err := search(t, Options{}, func(r *Run) {
		n++
		r.Go(func(a *Actor) {
			if a.Step("start") {
				a.Choose("pick", 2)
			}
		})
		r.State = func(s *State) { s.Add("unstable", n) }
	})
	if err == nil || !strings.Contains(err.Error(), "replay diverged") {
		t.Fatal(err)
	}
}

func TestProbeOnce(t *testing.T) {
	probes := 0
	Search(t, Options{}, func(r *Run) {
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
	})
	if probes != 1 {
		t.Fatal(probes)
	}
}

func TestWideChoice(t *testing.T) {
	var got []int
	Search(t, Options{MaxRuns: 2}, func(r *Run) {
		r.Go(func(a *Actor) { got = append(got, a.Choose("wide", 1<<30)) })
	})
	if fmt.Sprint(got) != "[0 1]" {
		t.Fatal(got)
	}
}

func TestPanicIncludesSchedule(t *testing.T) {
	_, err := search(t, Options{}, func(r *Run) {
		r.Go(func(a *Actor) {
			if a.Choose("pick", 2) == 1 {
				panic("boom")
			}
		})
	})
	if err == nil || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "0:pick/1") {
		t.Fatal(err)
	}
}

func TestSetupPanic(t *testing.T) {
	stopped := 0
	_, err := search(t, Options{}, func(r *Run) {
		r.Stop = func() { stopped++ }
		panic("setup failed")
	})
	if err == nil || !strings.Contains(err.Error(), "setup failed") || stopped != 1 {
		t.Fatal(err, stopped)
	}
}

func TestWakeState(t *testing.T) {
	for _, progress := range []bool{false, true} {
		_, err := search(t, Options{Exact: true}, func(r *Run) {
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
		})
		if progress && (err == nil || !strings.Contains(err.Error(), "lost wakeup")) || !progress && err != nil {
			t.Fatalf("progress=%t: %v", progress, err)
		}
	}
}
