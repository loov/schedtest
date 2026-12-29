package schedtest_test

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/loov/schedtest"
)

// TestPendingCallback covers a timer that has fired but still needs the lock
// when the operation it would cancel finishes.
func TestPendingCallback(t *testing.T) {
	var outcomes [3]bool
	schedtest.Search(t, func(r *schedtest.Scheduler) {
		mu := r.NewMutex("job")
		retired := false
		timer := r.AfterFunc("timeout", time.Hour, func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			if retired {
				outcomes[2] = true
			} else {
				outcomes[1] = true
			}
		})
		r.Go(func(a *schedtest.Actor) {
			mu.Lock(a)
			defer mu.Unlock()
			if timer.Stop() {
				outcomes[0] = true
			}
			retired = true
		})
		r.State = func(s *schedtest.State) { s.Bool(retired) }
	}, schedtest.Options{})
	if outcomes != [3]bool{true, true, true} {
		t.Fatal(outcomes)
	}
}

// TestSimultaneousCallbacks checks that callbacks due together can run in
// either order before the later deadline.
func TestSimultaneousCallbacks(t *testing.T) {
	orders := map[string]bool{}
	var order string
	schedtest.Search(t, func(r *schedtest.Scheduler) {
		order = ""
		for _, label := range []string{"a", "b"} {
			r.AfterFunc(label, time.Second, func(*schedtest.Actor) { order += label })
		}
		r.AfterFunc("c", 2*time.Second, func(*schedtest.Actor) { order += "c" })
		r.State = func(s *schedtest.State) { s.String(order) }
	}, schedtest.Options{Trace: func(_ []schedtest.Choice) { orders[order] = true }})
	if !orders["abc"] || !orders["bac"] {
		t.Fatal(orders)
	}
}

// A second sleep at the end of synctest time can crash the runtime.
// Keep that failure confined to a subprocess.
func TestNativeClockLimit(t *testing.T) {
	if os.Getenv("SCHEDTEST_CLOCK_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestNativeClockLimit$", "-test.timeout=20s")
		cmd.Env = append(os.Environ(), "SCHEDTEST_CLOCK_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}

	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		last := time.Duration(1<<63 - 1 - time.Now().UnixNano())
		s.AfterFunc("last tick", last, func(*schedtest.Actor) {
			if time.Now().UnixNano() != 1<<63-1 {
				panic("wrong time")
			}
		})
	}, schedtest.Options{})
	if err != nil {
		t.Fatal(err)
	}

	for _, delay := range []bool{false, true} {
		_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
			if delay {
				s.Delay = func() time.Duration { return 1 << 62 }
				s.Go("waiting", func(a *schedtest.Actor) {
					a.Await("wait", func() int { return 0 })
				})
			} else {
				s.AfterFunc("late", 1<<63-1, func(*schedtest.Actor) {})
			}
		}, schedtest.Options{MaxSteps: 5})
		if !errors.As(err, new(schedtest.Limitation)) {
			t.Errorf("Delay %t: want a clock limitation, got %v", delay, err)
		}
	}
}

// A truncated schedule releases both actors into deferred cleanup.
func TestConcurrentTimerStop(t *testing.T) {
	var wins atomic.Int32
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		tm := s.AfterFunc("alarm", time.Hour, func(*schedtest.Actor) {})
		s.Group("pair", 2, func(a *schedtest.Actor) {
			defer func() {
				if tm.Stop() {
					wins.Add(1)
				}
			}()
			a.Step("wait")
		})
	}, schedtest.Options{Schedule: "1,2"})
	if err != nil || wins.Load() != 1 {
		t.Fatalf("successful stops %d, err %v", wins.Load(), err)
	}
}

func TestTimerEntrySite(t *testing.T) {
	_, err := schedtest.Explore(t, func(s *schedtest.Scenario) {
		s.AfterFunc("alarm", time.Second, func(a *schedtest.Actor) { a.Fatal("failed timer") })
	}, schedtest.Options{})
	f, ok := errors.AsType[*schedtest.Failure](err)
	if !ok || len(f.Events) == 0 || !strings.Contains(f.Events[len(f.Events)-1].Site, "timer_test.go:") {
		t.Fatal(err)
	}
}

func TestNilRegistration(t *testing.T) {
	for _, register := range []func(*schedtest.Scheduler){
		func(r *schedtest.Scheduler) { r.Go(nil) },
		func(r *schedtest.Scheduler) { r.AfterFunc("timer", time.Hour, nil).Stop() },
	} {
		_, err := schedtest.Explore(t, func(s *schedtest.Scenario) { register(s.Scheduler) }, schedtest.Options{})
		if err == nil || !strings.Contains(err.Error(), "nil actor") {
			t.Error(err)
		}
	}
}
