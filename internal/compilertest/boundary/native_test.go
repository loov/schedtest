package boundary

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestCaseNativeReplay(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		setup := func(s *schedtest.Scenario, n *int) {
			s.Go("writer", func(a *schedtest.Actor) {
				delta := a.ChooseNamed("add", []string{"zero", "one"})
				*n += delta
			})
			s.Invariant(func() bool { return *n == 1 })
		}
		input := 1
		m, err := schedtest.CompileCase(&input, setup)
		if err != nil {
			t.Fatal(err)
		}
		input = 2
		_, err = m.Explore(schedtest.Options{Storage: func(schedtest.StorageStats) {}})
		f, ok := errors.AsType[*schedtest.Failure](err)
		if !ok {
			t.Fatal(err)
		}
		for range 2 {
			r, err := m.ReplayNative(t, f)
			if err != nil || !r.Reproduced || r.Native == nil || r.Reference == nil || r.Schedule != "0,0.1" || input != 2 {
				t.Fatal(err, r, input)
			}
		}

		refuse := func(machine schedtest.Compiled, failure error) {
			t.Helper()
			if r, err := machine.ReplayNative(t, failure); err == nil || r.Native != nil || r.Reproduced || r.Schedule != "" {
				t.Fatal("ran an invalid route", r, err)
			}
		}
		other, err := schedtest.CompileCase(&input, setup)
		if err != nil {
			t.Fatal(err)
		}
		refuse(other, f)
		edited := m
		edited.Initial = m.Resume(m.Initial, schedtest.Choice{Actor: 0})
		refuse(edited, f)
		edited = m
		edited.Check = func(schedtest.ModelState) error { return nil }
		refuse(edited, f)
		edited = m
		edited.Resume = func(schedtest.ModelState, schedtest.Choice) schedtest.ModelState { panic("used edited resume") }
		refuse(edited, f)
		refuse(m, errors.New("wrong failure"))
		refuse(m, &schedtest.Failure{Path: f.Path, Cause: schedtest.Violation("other invariant")})
		refuse(m, &schedtest.Failure{Path: []schedtest.Choice{{Actor: 0, Variant: -1}}, Cause: f.Cause})
		refuse(m, &schedtest.Failure{Path: []schedtest.Choice{{Actor: 0}}, Cause: f.Cause})
	})
}

// Even if a violation occurs at entry, a native actor can run ahead
// into an implicit operation before reaching another explicit step.
func TestCaseNativeRefuses(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		for _, setup := range []func(*schedtest.Scenario){
			func(s *schedtest.Scenario) {
				ch := make(chan int, 1)
				s.Go("send", func(*schedtest.Actor) { ch <- 1 })
				s.Invariant(func() bool { return false })
			},
			func(s *schedtest.Scenario) {
				var mu sync.Mutex
				s.Go("lock", func(*schedtest.Actor) { mu.Lock(); defer mu.Unlock() })
				s.Invariant(func() bool { return false })
			},
		} {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(schedtest.Options{})
			if _, ok := errors.AsType[schedtest.Violation](failure); !ok {
				t.Fatal(failure)
			}
			r, err := m.ReplayNative(t, failure)
			if err == nil || !strings.Contains(err.Error(), "native_test.go:") || r.Native != nil || r.Reproduced {
				t.Fatal(err, r)
			}
		}
	})
}

func TestCaseNativeAssertions(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			s.Group("reader", 2, func(a *schedtest.Actor) {
				if a.Index() == 1 {
					a.Fatalf("reader %d: value %d", a.Index(), a.Choose("pick", 2))
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{Schedule: "1,1.1"})
		r, err := m.ReplayNative(t, failure)
		if err != nil || !r.Reproduced || r.Schedule != "1,1.1" {
			t.Fatal(err, r, failure)
		}
		if value, ok := errors.AsType[schedtest.Violation](r.Native); !ok || value != "reader 1: value 1" {
			t.Fatal(r.Native)
		}

		for _, setup := range []func(*schedtest.Scenario){
			func(s *schedtest.Scenario) {
				s.Go("one", func(a *schedtest.Actor) { a.Fatal("same") })
				s.Go("two", func(a *schedtest.Actor) { a.Fatal("same") })
			},
			func(s *schedtest.Scenario) {
				s.Go("one", func(a *schedtest.Actor) { a.Fatal("same") })
				s.Invariant(func() bool { return false })
			},
		} {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(schedtest.Options{})
			r, err := m.ReplayNative(t, failure)
			if err == nil || !strings.Contains(err.Error(), "cannot distinguish") || r.Native != nil || r.Reproduced {
				t.Fatal(err, r)
			}
		}
	})
}

// A terminal failure has a finite witness. A paused actor may still
// satisfy the condition later, even after the same choices.
func TestCaseNativeProgress(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			var done bool
			s.Go("worker", func(a *schedtest.Actor) {
				done = a.Choose("finish", 2) == 0
				a.Step("last")
			})
			s.Eventually(func() bool { return done })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		f, ok := errors.AsType[*schedtest.Failure](failure)
		if !ok {
			t.Fatal(failure)
		}
		r, err := m.ReplayNative(t, f)
		if err != nil || !r.Reproduced || r.Schedule != "0,0.1,0" {
			t.Fatal(r, err)
		}
		for _, cause := range []error{r.Reference, r.Native} {
			p, ok := errors.AsType[schedtest.ProgressError](cause)
			if !ok || p.CycleStart != -1 {
				t.Fatal(cause)
			}
		}
		for _, stale := range []*schedtest.Failure{
			{Path: f.Path[:2], Cause: f.Cause},
			{Path: f.Path, Cause: schedtest.ProgressError{CycleStart: 0}},
			{Path: []schedtest.Choice{{}, {Label: "finish"}, {Label: "last"}}, Cause: f.Cause},
		} {
			if r, err := m.ReplayNative(t, stale); err == nil || r.Native != nil || r.Schedule != "" {
				t.Fatal("ran without terminal witness", r, err)
			}
		}
	})
}

func nativePick(a *schedtest.Actor) int {
	a.Step("ready")
	return a.Choose("pick", 2)
}

func nativeSum(a *schedtest.Actor) int {
	return nativePick(a) + nativePick(a)
}

func nativeRecur(a *schedtest.Actor, n int) int {
	if n == 0 {
		a.Step("leaf")
		return 1
	}
	return nativeRecur(a, n-1)
}

func nativeLock(mu *sync.Mutex) {
	mu.Lock()
	mu.Unlock()
}

func TestCaseNativeHelpers(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			var sum int
			s.Go("worker", func(a *schedtest.Actor) { sum = nativeSum(a) })
			s.Invariant(func() bool { return sum < 2 })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		if r, err := m.ReplayNative(t, f); err != nil || !r.Reproduced || r.Schedule != "0,0,0.1,0,0.1" {
			t.Fatal(r, err)
		}

		// The outer calls alone look like ordinary direct calls.
		// Check the bodies before starting any native actor.
		for _, setup := range []func(*schedtest.Scenario){
			func(s *schedtest.Scenario) {
				var x int
				s.Go("call", func(a *schedtest.Actor) { x = nativeRecur(a, 2) })
				s.Invariant(func() bool { return x == 0 })
			},
			func(s *schedtest.Scenario) {
				var mu sync.Mutex
				s.Go("call", func(a *schedtest.Actor) { nativeLock(&mu) })
				s.Invariant(func() bool { return false })
			},
		} {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, f := m.Explore(schedtest.Options{})
			if r, err := m.ReplayNative(t, f); err == nil || !strings.Contains(err.Error(), "native_test.go:") || r.Native != nil || r.Schedule != "" {
				t.Fatal(r, err)
			}
		}
	})
}

func nativeAssert(a *schedtest.Actor, n int) int {
	a.Step("ready")
	if n == 1 {
		a.Fatalf("chosen %d", n)
	}
	return n
}

func TestCaseNativeHelperAssertion(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		m, err := schedtest.Compile(func(s *schedtest.Scenario) {
			s.Go("worker", func(a *schedtest.Actor) { nativeAssert(a, a.Choose("pick", 2)) })
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		if r, err := m.ReplayNative(t, f); err != nil || !r.Reproduced || r.Schedule != "0,0.1,0" {
			t.Fatal(r, err, f)
		}
	})
}

type replayMutex = sync.Mutex

func lockedCase[T ~int](mu *replayMutex, n *T) {
	mu.Lock()
	defer mu.Unlock()
	for range *n {
		mu.Lock()
	}
}

// Both the compact journal and the ID view must explain the failure
// using the argument at CompileCase, even when replay first binds later.
func TestCaseLockHistory(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		n := 1
		m, err := schedtest.CompileCase(&n, func(s *schedtest.Scenario, n *int) {
			var mu sync.Mutex
			s.Go("double", func(*schedtest.Actor) { lockedCase(&mu, n) })
		})
		if err != nil {
			t.Fatal(err)
		}
		n = 0
		for _, opts := range []schedtest.Options{{}, {Storage: func(schedtest.StorageStats) {}}, {Compact: true, Audit: true}} {
			_, err := m.Explore(opts)
			var f *schedtest.Failure
			if !errors.As(err, &f) || len(f.WaitFor) != 1 || f.WaitFor[0].AcquiredBy != 0 || f.WaitFor[0].Operation != "Mutex.Lock" {
				t.Fatal(err)
			}
		}
	})
}

// Projection runs the original Go code. An edit that can change the
// failure must disable it even when a managed frame runs the search.
func TestEditedNativeReplay(t *testing.T) {
	schedtest.Run(t, func(t *testing.T) {
		setup := func(s *schedtest.Scenario) {
			n := 0
			s.Go("actor", func(a *schedtest.Actor) { n = 1 })
			s.Invariant(func() bool { return n == 0 })
		}
		check := func(m schedtest.Compiled, err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(schedtest.Options{})
			if r, issue := m.ReplayNative(t, failure); issue != nil || !r.Reproduced {
				t.Fatalf("unmodified: %+v %v, failure %v", r, issue, failure)
			}
			for _, edit := range []func(*schedtest.Compiled){
				func(m *schedtest.Compiled) { m.Initial = m.Resume(m.Initial, schedtest.Choice{Actor: 0}) },
				func(m *schedtest.Compiled) { m.Check = func(schedtest.ModelState) error { return nil } },
				func(m *schedtest.Compiled) { m.Resume = nil },
				func(m *schedtest.Compiled) { m.Terminal = func(schedtest.ModelState) error { return nil } },
			} {
				copy := m
				edit(&copy)
				if r, issue := copy.ReplayNative(t, failure); issue == nil || r.Native != nil || r.Reproduced {
					t.Errorf("replayed edited machine: %+v, %v", r, issue)
				}
			}
		}
		for _, mode := range []schedtest.ModelMode{schedtest.ModelOptimized, schedtest.ModelReference, schedtest.ModelCompare} {
			cfg := schedtest.ModelConfig{MaxInstructions: 10000, Mode: mode}
			check(cfg.Compile(setup))
			check(cfg.CompileLinear(0, func(s, i int) (int, int) { return s, i }, func(s *schedtest.Scenario, h *schedtest.History[int, int]) {
				s.Go("bad result", func(a *schedtest.Actor) { h.End(h.Begin(1), 2) })
			}))
		}
	})
}
