package modeltest

import (
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// TestSynchronization checks that initialization runs once and readers observe
// the writers' synchronized updates.
func TestSynchronization(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		var wg sync.WaitGroup
		var mu sync.RWMutex
		var once sync.Once
		var calls, writes int
		wg.Add(2)
		for range 2 {
			s.Go("", func(a *schedtest.Actor) {
				defer wg.Done()
				once.Do(func() { a.Step("init"); calls++ })
				if calls != 1 {
					panic("once returned early")
				}
				mu.Lock()
				defer mu.Unlock()
				n := writes
				a.Step("write")
				writes = n + 1
			})
		}
		s.Go("", func(a *schedtest.Actor) {
			mu.RLock()
			n := writes
			a.Step("read")
			if writes != n {
				panic("concurrent write")
			}
			mu.RUnlock()
			wg.Wait()
			if writes != 2 {
				panic("wait returned early")
			}
		})
	}
	m, err := schedtest.Compile(setup)
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// TestMisuse checks that the model fails like Go for misuse of channels and
// sync types, and that a receive from a closed channel succeeds.
func TestMisuse(t *testing.T) {
	for want, setup := range map[string]func(*schedtest.Scenario){
		"close of nil channel": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var ch chan int
				close(ch)
			})
		},
		"close of closed channel": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ch := make(chan int)
				close(ch)
				close(ch)
			})
		},
		"send on closed channel": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ch := make(chan int, 1)
				close(ch)
				ch <- 1
			})
		},
		"sync: unlock of unlocked mutex": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var mu sync.Mutex
				mu.Unlock()
			})
		},
		"sync: Unlock of unlocked RWMutex": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var mu sync.RWMutex
				mu.Unlock()
			})
		},
		"sync: RUnlock of unlocked RWMutex": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var mu sync.RWMutex
				mu.RUnlock()
			})
		},
		"sync: negative WaitGroup counter": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var wg sync.WaitGroup
				wg.Done()
			})
		},
		"deadlock": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				var once sync.Once
				once.Do(func() { once.Do(func() {}) })
			})
		},
		"": func(s *schedtest.Scenario) {
			s.Go("", func(*schedtest.Actor) {
				ch := make(chan int)
				close(ch)
				if x, ok := <-ch; x != 0 || ok {
					panic("closed receive")
				}
			})
		},
	} {
		t.Run(want, func(t *testing.T) {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Explore(schedtest.Options{})
			if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
				t.Fatalf("want %q, got %v", want, err)
			}
		})
	}
}

// TestUncontendedWriteLock counts the steps of a write lock that no other
// actor holds or waits for. Arriving takes a step of its own so readers
// can still slip in first, but a writer that then finds the lock free
// acquires it at once, as Go does, instead of queuing in a third step.
func TestUncontendedWriteLock(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.RWMutex
		n := 0
		s.Go("writer", func(*schedtest.Actor) {
			mu.Lock()
			n++
			mu.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Search(t, schedtest.Options{}); got.Steps != 2 {
		t.Fatal(got)
	}
}

type onePair struct{ calls, tag int }

// TestOnceFunctions checks that the functions from sync.OnceFunc,
// OnceValue and OnceValues run their callback once, and that a caller
// arriving while the callback yields waits for its result.
func TestOnceFunctions(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		calls := 0
		f := sync.OnceFunc(func() { calls++ })
		g := sync.OnceValue(func() onePair {
			calls++
			runtime.Gosched()
			return onePair{calls, 7}
		})
		h := sync.OnceValues(func() (int, error) {
			calls++
			runtime.Gosched()
			return calls, nil
		})
		s.Group("call", 2, func(a *schedtest.Actor) {
			f()
			if p := g(); p != (onePair{2, 7}) {
				a.Fatalf("OnceValue returned %d, %d", p.calls, p.tag)
			}
			if n, err := h(); n != 3 || err != nil {
				a.Fatalf("OnceValues returned %v, %v", n, err)
			}
		})
		s.Invariant(func() bool { return calls <= 3 })
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}

// TestSignalInSetup checks that a notification without waiters does
// nothing in setup.
func TestSignalInSetup(t *testing.T) {
	schedtest.Both(t, func(s *schedtest.Scenario) {
		var mu sync.Mutex
		c := sync.NewCond(&mu)
		c.Signal()
		c.Broadcast()
		s.Go("", func(*schedtest.Actor) { c.Signal() })
	})
}

// TestParkedReader checks that a writer that finds the lock free takes it in
// one step, whether or not a reader is parked at the lock. Parking is no
// write that another step could depend on, so a writer that behaves
// differently for a parked reader has states that partial order skips.
func TestParkedReader(t *testing.T) {
	for _, op := range []string{"RLock", "RLocker", "TryRLock", "Lock"} {
		m, err := schedtest.CompileCase(op, func(s *schedtest.Scenario, op string) {
			var rw sync.RWMutex
			s.Go("writer", func(*schedtest.Actor) {
				rw.Lock()
				rw.Unlock()
			})
			s.Go(op, func(*schedtest.Actor) {
				switch op {
				case "RLock":
					rw.RLock()
					rw.RUnlock()
				case "RLocker":
					l := rw.RLocker()
					l.Lock()
					l.Unlock()
				case "TryRLock":
					if rw.TryRLock() {
						rw.RUnlock()
					}
				case "Lock":
					rw.Lock()
					rw.Unlock()
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, reduction := range []schedtest.Reduction{schedtest.ReductionPartialOrder, schedtest.ReductionDynamicOrder, schedtest.ReductionDPOR} {
			if _, err := m.Explore(schedtest.Options{Reduction: reduction, Verify: true}); err != nil {
				t.Errorf("%s, reduction %d: %v", op, reduction, err)
			}
		}
	}
}

// A writer which made TryRLock fail already owns Go's writer mutex.
func TestAnnouncedWriter(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var mu sync.RWMutex
		mu.RLock()
		first := false
		s.Go("writer", func(*schedtest.Actor) { mu.Lock(); first = true; mu.Unlock() })
		s.Go("late", func(*schedtest.Actor) {
			if mu.TryRLock() {
				mu.RUnlock()
				mu.RUnlock()
				return
			}
			mu.RUnlock()
			mu.Lock()
			if !first {
				panic("passed the announced writer")
			}
			mu.Unlock()
		})
	}, schedtest.Options{})
}
