package modeltest

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/native"
)

// A regression in ReplayNative could kill the process or fail the host
// test directly. Keep that risk inside a child running only this test.
func nativeChild(t *testing.T) bool {
	t.Helper()
	const marker = "SCHEDTEST_REPLAY_CHILD"
	if os.Getenv(marker) == t.Name() {
		return true
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), bin, "-test.run=^"+t.Name()+"$", "-test.timeout=30s")
	cmd.Env = append(os.Environ(), marker+"="+t.Name())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("replay child: %v\n%s", err, out)
	}
	return false
}

func badUnlock(mu *sync.Mutex) { mu.Unlock() }

func TestNativeFatalUnlock(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	for i := range 5 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			var mu sync.Mutex
			var rw sync.RWMutex
			s.Go("actor", func(*schedtest.Actor) {
				switch i {
				case 0:
					badUnlock(&mu)
				case 1:
					rw.Unlock()
				case 2:
					defer rw.RUnlock()
				case 3:
					sync.NewCond(&mu).Wait()
				case 4:
					panic("sync: unlock of unlocked mutex")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		if f, ok := errors.AsType[*schedtest.Failure](failure); !ok || !f.Matches(f) {
			t.Fatalf("case %d: %v", i, failure)
		}
		replay, err := m.ReplayNative(t, failure)
		if i == 4 {
			if err != nil || !replay.Reproduced {
				t.Fatalf("ordinary panic: %+v, %v", replay, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "fatal") || replay.Native != nil || replay.Reference == nil {
			t.Errorf("case %d: %+v, %v", i, replay, err)
		}
	}
}

func nativeReport[T any](t *testing.T, value T) { t.Helper(); t.Errorf("wrong %v", value) }

func TestNativeCapturedTest(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	alias := t
	for i := range 5 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			s.Go("actor", func(a *schedtest.Actor) {
				switch i {
				case 0:
					t.Error("wrong")
				case 1:
					nativeReport(alias, i)
				case 2:
					alias.Fatal("wrong")
				case 3:
					t.Fatalf("wrong %d", i)
				case 4:
					a.Fatal("other branch")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, failure := m.Explore(schedtest.Options{})
		if failure == nil || t.Failed() {
			t.Fatal("model should report the assertion without affecting this test")
		}
		replay, err := m.ReplayNative(t, failure)
		if err == nil || !strings.Contains(err.Error(), "testing.T") || replay.Native != nil || t.Failed() {
			t.Fatalf("case %d: %+v, %v", i, replay, err)
		}
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("actor", func(a *schedtest.Actor) { a.Fatal("wrong") })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	if r, err := m.ReplayNative(t, failure); err != nil || !r.Reproduced {
		t.Fatalf("actor assertion: %+v, %v", r, err)
	}
}

func deferredUnlock[T sync.Locker](mu T) { mu.Unlock() }

func TestNativeDeferredUnlock(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	for i := range 5 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			var mu sync.Mutex
			var rw sync.RWMutex
			s.Go("actor", func(a *schedtest.Actor) {
				switch i {
				case 0:
					defer mu.Unlock()
					panic("boom")
				case 1:
					defer func() { rw.RUnlock() }()
					var zero int
					_ = 1 / zero
				case 2:
					alias := &mu
					defer deferredUnlock(alias)
					a.Fatal("abandoned")
				case 3:
					for range 2 {
						defer mu.Unlock()
					}
					mu.Lock()
					panic("boom")
				case 4:
					mu.Lock()
					defer mu.Unlock()
					panic("boom")
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, f)
		if i == 4 {
			if err != nil || !r.Reproduced {
				t.Fatalf("valid unlock: %+v, %v", r, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "fatal") || r.Native != nil || r.Reference == nil {
			t.Errorf("%d: %+v, %v", i, r, err)
		}
	}
}

func TestNativeCanceledUnlock(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	for _, locked := range []bool{false, true} {
		m, err := schedtest.CompileCase(locked, func(s *schedtest.Scenario, locked bool) {
			var mu sync.Mutex
			s.Go("worker", func(a *schedtest.Actor) {
				if locked {
					mu.Lock()
				}
				defer mu.Unlock()
				a.Step("between")
				if !locked {
					mu.Lock()
				}
			})
			s.Go("failure", func(*schedtest.Actor) { panic("bad") })
		})
		if err != nil {
			t.Fatal(err)
		}
		schedule := "0,1"
		if locked {
			schedule = "0,0,1"
		}
		_, f := m.Explore(schedtest.Options{Schedule: schedule})
		r, err := m.ReplayNative(t, f)
		if locked {
			if err != nil || !r.Reproduced {
				t.Fatalf("valid cancellation: %+v, %v", r, err)
			}
		} else if err == nil || !strings.Contains(err.Error(), "fatal") || r.Native != nil || r.Reference == nil {
			t.Errorf("cancellation: %+v, %v", r, err)
		}
	}
}

var (
	nativeAttempts int
	nativeKeys     = map[int]int{}
	nativeQueue    = make(chan int, 1)
)

func putNative[T any](c chan T, x T) { c <- x }

func TestNativeGlobal(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	for _, setup := range []func(*schedtest.Scenario){
		countNativeAttempts,
		func(s *schedtest.Scenario) {
			s.Go("write", func(a *schedtest.Actor) {
				m := nativeKeys
				m[0]++
				a.Fatal("write")
			})
		},
		func(s *schedtest.Scenario) {
			s.Go("send", func(a *schedtest.Actor) {
				putNative(nativeQueue, 1)
				a.Fatal("send")
			})
		},
	} {
		m, err := schedtest.Compile(setup)
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		for range 2 {
			r, err := m.ReplayNative(t, f)
			if err == nil || !strings.Contains(err.Error(), "global") || r.Native != nil {
				t.Errorf("ran native code: %+v, %v", r, err)
				break
			}
		}
	}
	if nativeAttempts != 0 || len(nativeKeys) != 0 || len(nativeQueue) != 0 {
		t.Fatal("native code modified globals")
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("read", func(a *schedtest.Actor) {
			if len(nativeQueue) == 0 && len(nativeKeys) == 0 {
				a.Fatal("empty")
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, f := m.Explore(schedtest.Options{})
	if r, err := m.ReplayNative(t, f); err != nil || !r.Reproduced {
		t.Fatalf("read only: %+v, %v", r, err)
	}
}

func countNativeAttempts(s *schedtest.Scenario) {
	s.Go("count", func(a *schedtest.Actor) {
		nativeAttempts++
		if nativeAttempts == 1 {
			a.Fatal("first")
		}
	})
}

func TestNativeHiddenTail(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	for i := range 4 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			var bad bool
			var mu, good sync.Mutex
			s.Invariant(func() bool { return !bad })
			s.Go("actor", func(a *schedtest.Actor) {
				bad = true
				switch i {
				case 0:
					a.Step("wait")
				case 1:
					a.Choose("wait", 2)
				case 2:
					good.Lock()
				case 3:
					for range 2 {
						good.Lock()
						good.Unlock()
					}
				}
				badUnlock(&mu)
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, f)
		if i < 2 {
			if err != nil || !r.Reproduced {
				t.Errorf("explicit gate %d: %+v, %v", i, r, err)
			}
		} else if err == nil || r.Native != nil || r.Reference == nil || !strings.Contains(err.Error(), "native_safety_test.go:") {
			t.Errorf("hidden gate %d: %+v, %v", i, r, err)
		}
	}
}

func TestNativeCleanupOrder(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	for i := range 4 {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			var done bool
			var mu sync.Mutex
			early := func(a *schedtest.Actor) { defer func() { done = true }(); a.Step("wait") }
			fail := func(*schedtest.Actor) {
				defer func() {
					if done == (i%2 == 1) {
						badUnlock(&mu)
					}
				}()
				panic("boom")
			}
			if i < 2 {
				s.Go("early", early)
				s.Go("fail", fail)
			} else {
				s.Go("fail", fail)
				s.Go("early", early)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		schedule := "0,1"
		if i >= 2 {
			schedule = "1,0"
		}
		_, f := m.Explore(schedtest.Options{Schedule: schedule})
		r, err := m.ReplayNative(t, f)
		if i%2 == 1 {
			if err != nil || !r.Reproduced {
				t.Errorf("valid %d: %+v, %v", i, r, err)
			}
		} else if err == nil || r.Native != nil || !strings.Contains(err.Error(), "fatal") {
			t.Errorf("unsafe %d: %+v, %v", i, r, err)
		}
	}
}

func TestNativeCanceledPeers(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		var done bool
		s.Go("first", func(a *schedtest.Actor) { defer func() { done = true }(); a.Step("wait") })
		s.Go("second", func(a *schedtest.Actor) {
			defer func() {
				if !done {
					badUnlock(&mu)
				}
			}()
			a.Step("wait")
		})
		s.Go("last", func(*schedtest.Actor) { panic("boom") })
	})
	if err != nil {
		t.Fatal(err)
	}
	_, f := m.Explore(schedtest.Options{Schedule: "0,1,2"})
	if r, err := m.ReplayNative(t, f); err != nil || !r.Reproduced {
		t.Fatalf("%+v, %v", r, err)
	}
}

// Dropping a gap at an actor switch can move an atomic load before
// its store, or send Go into a mutex wait that synctest cannot settle.
func TestNativeImplicitSwitch(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	for i, path := range []string{"0,1,1,0", "0,0,1,0,1", "1,1,0,0", "0,0,0,1,1"} {
		m, err := schedtest.CompileCase(i, func(s *schedtest.Scenario, i int) {
			var mu sync.Mutex
			if i%2 == 0 {
				var ready atomic.Bool
				s.Go("actor", func(*schedtest.Actor) {
					if !ready.Load() {
						badUnlock(&mu)
					}
					panic("boom")
				})
				s.Go("peer", func(*schedtest.Actor) { ready.Store(true) })
			} else {
				s.Go("hold", func(a *schedtest.Actor) {
					mu.Lock()
					a.Step("release")
					mu.Unlock()
				})
				s.Go("waiter", func(*schedtest.Actor) {
					lockAndRelease(&mu)
					panic("boom")
				})
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{Schedule: path})
		r, err := m.ReplayNative(t, f)
		if i >= 2 {
			if err != nil || !r.Reproduced {
				t.Errorf("uninterrupted %s: %+v, %v", path, r, err)
			}
		} else if err == nil || r.Native != nil || r.Reference == nil || !strings.Contains(err.Error(), "native_safety_test.go:") {
			t.Errorf("interrupted %s: %+v, %v", path, r, err)
		}
	}
}

func lockAndRelease[T sync.Locker](mu T) {
	mu.Lock()
	defer mu.Unlock()
}

func TestNativeImplicitChoice(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		c := make(chan bool, 1)
		c <- true
		s.Go("select", func(*schedtest.Actor) {
			select {
			case <-c:
			case <-c:
			}
			panic("boom")
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, f := m.Explore(schedtest.Options{})
	r, err := m.ReplayNative(t, f)
	if err == nil || r.Native != nil || r.Reference == nil || !strings.Contains(err.Error(), "native_safety_test.go:") {
		t.Errorf("implicit choice: %+v, %v", r, err)
	}
}

// The runtime can change panic(nil) semantics even after compilation.
// Check setup, actor execution and replay in a child so other tests
// keep their original GODEBUG setting.
func TestLegacyPanicNil(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	t.Setenv("GODEBUG", "panicnil=0")
	setup := func(s *schedtest.Scenario) {
		s.Go("panic", func(*schedtest.Actor) { panicUntypedNil() })
	}
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	_, failure := m.Explore(schedtest.Options{})
	if failure == nil {
		t.Fatal("missed panic(nil)")
	}
	t.Setenv("GODEBUG", "panicnil=1")
	check := func(where string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "panicnil=1") {
			t.Errorf("%s: expected unsupported panicnil=1, got %v", where, err)
		}
	}
	_, err = native.Explore(t, setup, schedtest.Options{})
	check("native", err)
	_, err = schedtest.Compile(func(s *schedtest.Scenario) {
		s.Go("recover", func(*schedtest.Actor) {
			defer func() {
				if recover() != nil {
					panic("unexpected non-nil panic")
				}
			}()
			panic(nil)
		})
	})
	check("compile", err)
	_, err = m.Explore(schedtest.Options{})
	check("model", err)
	_, err = m.ReplayNative(t, failure)
	check("replay", err)
	t.Setenv("GODEBUG", "panicnil=1,panicnil=0")
	if r, err := m.ReplayNative(t, failure); err != nil || !r.Reproduced {
		t.Fatalf("restored panicnil=0: reproduced=%t, %v", r.Reproduced, err)
	}
}

func nativeRejectedStop() { panic("entered rejected call") }

func TestNativeModelStop(t *testing.T) {
	if !nativeChild(t) {
		return
	}
	for which := range 3 {
		cfg := schedtest.ModelConfig{MaxInstructions: 100, Reject: []string{"modeltest.nativeRejectedStop"}}
		m, err := schedtest.CompileCaseWithConfig(cfg, which, func(s *schedtest.Scenario, which int) {
			s.Go("actor", func(a *schedtest.Actor) {
				a.Step("start")
				switch which {
				case 0:
					//schedtest:assert false
					panic("ran past assertion")
				case 1:
					nativeRejectedStop()
				case 2:
					sum := 0
					for i := range 500 {
						sum += i
					}
					panic(sum)
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, f := m.Explore(schedtest.Options{})
		r, err := m.ReplayNative(t, f)
		if err == nil || r.Reference == nil || r.Native != nil || !strings.Contains(err.Error(), "cannot stop actor") {
			t.Errorf("case %d: model %.96v, native %.96v, err %v", which, f, r.Native, err)
		}
	}
}
