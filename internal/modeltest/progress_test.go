package modeltest

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

func TestEventually(t *testing.T) {
	for target := 0; target <= 3; target++ {
		m, err := schedtest.CompileCase(target, func(s *schedtest.Scenario, want int) {
			x := 0
			s.Eventually(func() bool { return x == want })
			s.Go("change", func(a *schedtest.Actor) {
				x = 1
				a.Step("between")
				x = 2
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if target <= 2 {
			if err != nil {
				t.Fatal(target, err)
			}
			continue
		}
		var progress schedtest.ProgressError
		if !errors.As(err, &progress) || progress.CycleStart != -1 {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{Schedule: schedtest.Schedule(err.(*schedtest.Failure).Path)})
		if !errors.As(err, &progress) {
			t.Fatal(err)
		}
	}
}

func TestEventuallyReadOnly(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		x := 0
		s.Go("run", func(a *schedtest.Actor) { x++ })
		s.Eventually(func() bool { x++; return true })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "changed shared state") {
		t.Fatal(err)
	}
}

type counters struct{ Total, Free int }

func badDecrement(s *schedtest.Scenario) {
	count := counters{3, 3}
	s.Go("take", func(a *schedtest.Actor) { count.Free -= 1 + a.Choose("amount", 2) })
	schedtest.Transition(s, func() counters { return count }, func(a, b counters) bool {
		return a.Total == b.Total && a.Free-b.Free <= 1
	})
}

func TestTransition(t *testing.T) {
	m, err := schedtest.Compile(badDecrement)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []schedtest.Options{{Auto: true}, {Seed: 7}, {Schedule: "0,0.1"}} {
		_, err = m.Explore(o)
		var violation schedtest.Violation
		if !errors.As(err, &violation) || !strings.Contains(string(violation), "progress_test.go") {
			t.Fatal(err)
		}
	}
	_, err = native.Explore(t, badDecrement, schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "progress_test.go") {
		t.Fatal(err)
	}
}

func probeCounter(s *schedtest.Scenario) {
	var mu sync.Mutex
	cond := sync.NewCond(&mu)
	var data [40]int
	try := func() bool {
		mu.Lock()
		defer mu.Unlock()
		data[0]++
		data[39]++
		cond.Signal()
		return data[0] == 2 && data[39] == 2
	}
	held := false
	s.Go("update", func(a *schedtest.Actor) {
		mu.Lock()
		held = true
		data[0], data[39] = 1, 1
		a.Step("held")
		if s.Can(try) {
			a.Fatal("acquired held lock")
		}
		held = false
		mu.Unlock()
		if !s.Can(try) {
			a.Fatal("probe failed")
		}
	})
	s.Invariant(func() bool {
		return data[0] == 1 && data[39] == 1 && s.Can(try) != held || data[0] == 0 && data[39] == 0
	})
	s.Eventually(func() bool { return s.Can(try) })
}

func TestCan(t *testing.T) {
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
		cfg := schedtest.ModelConfig{Mode: mode}
		cfg.Check(t, func(s *schedtest.Scenario) {
			var values [40]int
			advance := func() bool { values[0]++; values[39]++; return values[0] == 2 && values[39] == 2 }
			s.Go("update", func(a *schedtest.Actor) { values[0], values[39] = 1, 1 })
			s.Invariant(func() bool {
				for range 2 {
					if !s.Can(advance) || values[0] != 1 || values[39] != 1 {
						return false
					}
				}
				return true
			})
		}, schedtest.Options{})
		cfg.Check(t, probeCounter, schedtest.Options{})
	}
}

func TestCanRejectsChoices(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("probe", func(a *schedtest.Actor) { s.Can(func() bool { return a.Choose("pick", 2) == 0 }) })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if !errors.As(err, new(schedtest.Limitation)) || !strings.Contains(err.Error(), "unsupported scheduling point in Can") {
		t.Fatal(err)
	}
}

// TestCanRejectsGo starts a goroutine in a probe, which cannot run it.
func TestCanRejectsGo(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var wg sync.WaitGroup
		ch := make(chan int)
		s.Go("probe", func(a *schedtest.Actor) {
			switch a.Choose("start", 4) {
			case 0:
				s.Can(func() bool { go func() {}(); return true })
			case 1:
				s.Can(func() bool { go close(ch); return true })
			case 2:
				s.Can(func() bool { wg.Go(func() {}); return true })
			case 3:
				s.Can(func() bool { wg.Go(nil); return true })
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		_, err = m.Explore(schedtest.Options{Schedule: fmt.Sprintf("0,0.%d", i)})
		if f, ok := errors.AsType[*schedtest.Failure](err); !ok || f.Matches(f) || !strings.Contains(err.Error(), "go in Can probe") {
			t.Errorf("choice %d: %v", i, err)
		}
	}
}

func TestReplayNativeChecks(t *testing.T) {
	for _, setup := range []func(*schedtest.Scenario){badDecrement, func(s *schedtest.Scenario) {
		s.Go("once", func(a *schedtest.Actor) {})
		s.Eventually(func() bool { return false })
	}} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		result, err := m.ReplayNative(t, failure)
		if err != nil || !result.Reproduced {
			t.Fatal(err, failure, result.Native)
		}
	}
}

func TestEventuallyRejectsNotification(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		cond := sync.NewCond(new(sync.Mutex))
		s.Go("actor", func(a *schedtest.Actor) {})
		s.Eventually(func() bool { cond.Broadcast(); return true })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if err == nil || !strings.Contains(err.Error(), "read-only check") {
		t.Fatal(err)
	}
}

func TestConditionWaiters(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var mu sync.Mutex
		ready := sync.NewCond(&mu)
		other := sync.NewCond(&mu)
		open := false
		s.Group("wait", 2, func(a *schedtest.Actor) {
			mu.Lock()
			for !open {
				ready.Wait()
			}
			mu.Unlock()
		})
		s.Go("notify", func(a *schedtest.Actor) {
			mu.Lock()
			open = true
			n := s.Waiters(ready)
			ready.Signal()
			if s.Waiters(ready) != max(0, n-1) || s.Waiters(other) != 0 {
				a.Fatal("signal changed the wrong wait set")
			}
			ready.Broadcast()
			if s.Waiters(ready) != 0 {
				a.Fatal("broadcast left a waiter")
			}
			mu.Unlock()
		})
	}
	for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelCompare} {
		schedtest.ModelConfig{Mode: mode}.Check(t, setup, schedtest.Options{})
	}
}

func TestWaitersSeesParkedActor(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		mu := new(sync.Mutex)
		cond := sync.NewCond(mu)
		s.Go("wait", func(a *schedtest.Actor) {
			mu.Lock()
			cond.Wait()
			mu.Unlock()
		})
		s.Invariant(func() bool { return s.Waiters(cond) == 0 })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	var violation schedtest.Violation
	if !errors.As(err, &violation) {
		t.Fatal(err)
	}
}

// TestReplayNativeStutter checks that native replay names stuttering as
// unsupported. The path stops while actors can still run, which is not a
// deadlock.
func TestReplayNativeStutter(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		done := false
		s.Go("finish", func(a *schedtest.Actor) { a.Step("finish"); done = true })
		s.Go("other", func(a *schedtest.Actor) { a.Step("other") })
		s.Eventually(func() bool { return done })
	})
	if err != nil {
		t.Fatal(err)
	}
	// The other actor has to finish, so the path takes steps before it
	// stutters.
	fair := func(c schedtest.Choice) bool { return c.Actor == 1 }
	_, failure := m.Explore(schedtest.Options{Stutter: true, FairActions: []schedtest.Action{fair}})
	if !errors.As(failure, new(schedtest.ProgressError)) {
		t.Fatal(failure)
	}
	if _, err := m.ReplayNative(t, failure); err == nil || !strings.Contains(err.Error(), "stutter") {
		t.Fatal(err)
	}
}

func TestReplayNativePanicText(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("panic", func(a *schedtest.Actor) { panic("invariant failed: oops") })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	result, err := m.ReplayNative(t, failure)
	if err != nil || !result.Reproduced {
		t.Fatal(err, failure, result.Native)
	}
}

func TestTransitionAddress(t *testing.T) {
	type observation struct{ M [1]*int }
	for _, setup := range []func(*schedtest.Scenario){
		func(s *schedtest.Scenario) {
			var ch chan int
			s.Go("", func(a *schedtest.Actor) { ch = make(chan int); a.Step("replace"); ch = make(chan int) })
			schedtest.Transition(s, func() chan int { return ch }, func(before, after chan int) bool { return before == nil || before == after })
		},
		func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {})
			schedtest.Transition(s, func() observation { return observation{} }, func(a, b observation) bool { return a == b })
		},
	} {
		if _, err := schedtest.Compile(setup); err == nil || !strings.Contains(err.Error(), "Transition") || !strings.Contains(err.Error(), "progress_test.go:") {
			t.Errorf("address observation: %v", err)
		}
	}
}

// Both checks fail at the same step. The invariant takes precedence
// regardless of where setup registered the transition.
func TestTransitionOrder(t *testing.T) {
	for _, first := range []bool{false, true} {
		m, err := schedtest.CompileCase(first, func(s *schedtest.Scenario, first bool) {
			transition := func() {
				schedtest.Transition(s, func() int { return 0 }, func(int, int) bool { return false })
			}
			if first {
				transition()
			}
			s.Invariant(func() bool { return false })
			if !first {
				transition()
			}
			s.Go("step", func(*schedtest.Actor) {})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, failure)
		if err != nil || !r.Reproduced {
			t.Errorf("transition first %t: model %v, native %v, replay %v", first, failure, r.Native, err)
		}
	}
}

func TestReplayAfterRecover(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("actor", func(a *schedtest.Actor) {
			func() {
				defer func() { recover() }()
				panic("handled")
			}()
			a.Step("continued")
			a.Fatal("after recovery")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	stats, failure := m.Explore(schedtest.Options{})
	if failure == nil || stats.Steps != 2 {
		t.Fatalf("%d steps, %v", stats.Steps, failure)
	}
	if r, err := m.ReplayNative(t, failure); err != nil || !r.Reproduced || !errors.Is(r.Native, schedtest.Violation("after recovery")) {
		t.Fatalf("model %v, native %v, replay %v", failure, r.Native, err)
	}
}

func TestActorFatalRecover(t *testing.T) {
	setup := func(s *schedtest.Scenario, formatted bool) {
		s.Go("actor", func(a *schedtest.Actor) {
			func() {
				defer func() { recover() }()
				if formatted {
					a.Fatalf("bad %d", 3)
				} else {
					a.Fatal("bad", 3)
				}
			}()
			a.Step("continued")
		})
	}
	for _, formatted := range []bool{false, true} {
		stats, err := native.Explore(t, func(s *schedtest.Scenario) { setup(s, formatted) }, schedtest.Options{})
		if !errors.Is(err, schedtest.Violation("bad 3")) || stats.Steps != 1 {
			t.Errorf("formatted %v: %d steps, %v", formatted, stats.Steps, err)
		}
		m, err := schedtest.CompileCase(formatted, setup)
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, f)
		if err != nil || !r.Reproduced {
			t.Errorf("model %v, native %v, replay %v", f, r.Native, err)
		}
	}
}

func TestCanHeldLocks(t *testing.T) {
	schedtest.ModelConfig{Mode: schedtest.ModelCompare}.Check(t, func(s *schedtest.Scenario) {
		q, st := new(boundedQueue), new(lockStats)
		s.Go("probe", func(a *schedtest.Actor) {
			q.mu.Lock()
			st.rw.RLock()
			for range 2 {
				if !s.Can(func() bool {
					q.lenLocked()
					st.readLocked()
					st.rw.RUnlock()
					q.mu.Unlock()
					return q.length() == 0
				}) {
					a.Fatal("probe blocked")
				}
			}
			st.rw.RUnlock()
			q.mu.Unlock()
		})
	}, schedtest.Options{})
}

func TestCanViolation(t *testing.T) {
	for mode := range 3 {
		m, err := schedtest.CompileCase(mode, func(s *schedtest.Scenario, mode int) {
			q := new(boundedQueue)
			bad := func() bool { return q.lenLocked() == 0 }
			s.Go("probe", func(*schedtest.Actor) {
				switch mode {
				case 0:
					bad()
				case 1:
					s.Can(bad)
				}
			})
			if mode == 2 {
				s.Eventually(func() bool { return s.Can(bad) })
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if !errors.As(err, new(schedtest.Violation)) || errors.As(err, new(schedtest.Fault)) {
			t.Errorf("mode %d: want contract violation, got %v", mode, err)
		}
	}
}
