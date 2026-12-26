package modeltest

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// lockers returns the Locker a reader or waiter uses and the one a writer
// uses for each kind of lock.
func lockers(kind string) (sync.Locker, sync.Locker) {
	switch kind {
	case "Mutex":
		var mu sync.Mutex
		return &mu, &mu
	case "RWMutex":
		var mu sync.RWMutex
		return &mu, &mu
	case "RLocker":
		var mu sync.RWMutex
		return mu.RLocker(), &mu
	case "pointer":
		l := pointerLock{new(sync.Mutex)}
		return l, l
	case "queue":
		l := new(queueLock)
		return l, l
	case "channel":
		l := make(chanLock, 1)
		return l, l
	}
	l := new(spinLock)
	return l, l
}

// pointerLock is a Locker whose Unlock loads the lock.
type pointerLock struct{ mu *sync.Mutex }

func (l pointerLock) Lock()   { l.mu.Lock() }
func (l pointerLock) Unlock() { l.mu.Unlock() }

// queueLock is a Locker whose Unlock takes a lock of its own.
type queueLock struct {
	mu    sync.Mutex
	freed sync.WaitGroup
	held  bool
}

func (l *queueLock) Lock() {
	l.mu.Lock()
	for l.held {
		l.mu.Unlock()
		l.freed.Wait()
		l.mu.Lock()
	}
	l.held = true
	l.freed.Add(1)
	l.mu.Unlock()
}

func (l *queueLock) Unlock() {
	l.mu.Lock()
	l.held = false
	l.freed.Done()
	l.mu.Unlock()
}

// TestLockerCalls checks that Lock and Unlock through a sync.Locker exclude
// each other for a Mutex, an RWMutex and a read locker against a writer.
func TestLockerCalls(t *testing.T) {
	for _, kind := range []string{"Mutex", "RWMutex", "RLocker", "custom", "pointer", "queue", "channel"} {
		t.Run(kind, func(t *testing.T) {
			m, err := schedtest.CompileCase(kind, func(s *schedtest.Scenario, kind string) {
				reader, writer := lockers(kind)
				n := 0
				s.Go("reader", func(a *schedtest.Actor) {
					reader.Lock()
					defer reader.Unlock()
					x := n
					a.Step("read")
					if n != x {
						a.Fatal("write inside the read lock")
					}
				})
				s.Go("writer", func(*schedtest.Actor) {
					writer.Lock()
					n++
					writer.Unlock()
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			m.Search(t, schedtest.Options{})
		})
	}
}

// spinLock is a Locker written in the scenario package.
type spinLock struct{ mu sync.Mutex }

func (l *spinLock) Lock()   { l.mu.Lock() }
func (l *spinLock) Unlock() { l.mu.Unlock() }

// TestCondLockers waits on a condition for each kind of Locker. The wait
// loop must see the flag, and a waiter that misses the signal deadlocks.
func TestCondLockers(t *testing.T) {
	type condCase struct {
		kind         string
		loop, shared bool
	}
	for _, kind := range []string{"Mutex", "RWMutex", "RLocker", "custom", "pointer", "queue", "channel"} {
		t.Run(kind, func(t *testing.T) {
			for _, c := range []condCase{{kind, true, false}, {kind, false, false}, {kind, true, true}, {kind, false, true}} {
				m, err := schedtest.CompileCaseWithConfig(schedtest.ModelConfig{SharedMemory: c.shared}, c, func(s *schedtest.Scenario, cc condCase) {
					wait, signal := lockers(cc.kind)
					c := sync.NewCond(wait)
					ready := false
					s.Group("waiter", 2, func(a *schedtest.Actor) {
						c.L.Lock()
						if cc.loop {
							for !ready {
								c.Wait()
							}
						} else {
							// Waiting once, even after the flag is
							// set, misses the broadcast.
							c.Wait()
						}
						c.L.Unlock()
					})
					s.Go("signal", func(*schedtest.Actor) {
						signal.Lock()
						ready = true
						signal.Unlock()
						c.Broadcast()
					})
				})
				if err != nil {
					t.Fatal(err)
				}
				_, err = m.Explore(schedtest.Options{Verify: c.loop && !c.shared})
				if c.loop && err != nil {
					t.Fatal(err)
				}
				if !c.loop && (err == nil || !strings.Contains(err.Error(), "deadlock")) {
					t.Fatalf("expected a deadlock, got %v", err)
				}
			}
		})
	}
}

// TestLockerLoads locks through an interface in a program that nothing else
// has analyzed yet, so the wrappers for the sync methods have no bodies
// before this call needs them.
func TestLockerLoads(t *testing.T) {
	src, err := os.ReadFile("locker_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for name, setup := range map[string]func(*schedtest.Scenario){
		"Mutex": func(s *schedtest.Scenario) {
			var mu sync.Mutex
			c := sync.NewCond(&mu)
			s.Group("lock", 2, func(*schedtest.Actor) { c.L.Lock(); c.L.Unlock() })
		},
		"RWMutex": func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			c := sync.NewCond(&mu)
			s.Group("lock", 2, func(*schedtest.Actor) { c.L.Lock(); c.L.Unlock() })
		},
		"Map": func(s *schedtest.Scenario) {
			var m interface{ Store(key, value any) } = new(sync.Map)
			s.Go("store", func(*schedtest.Actor) { m.Store(1, 2) })
		},
	} {
		t.Run(name, func(t *testing.T) {
			// A program with an overlay stays out of the package cache.
			cfg := schedtest.ModelConfig{Overlay: map[string][]byte{"locker_test.go": src}}
			m, err := cfg.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			m.Search(t, schedtest.Options{})
		})
	}
}

// chanLock is a Locker whose Unlock blocks on a channel.
type chanLock chan struct{}

func (l chanLock) Lock()   { l <- struct{}{} }
func (l chanLock) Unlock() { <-l }

// TestCondUnlockWaits checks a Locker whose Unlock parks after Wait joined
// the wait list. A signal in between counts for the waiter.
func TestCondUnlockWaits(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		l := make(chanLock, 1)
		c := sync.NewCond(l)
		s.Go("waiter", func(*schedtest.Actor) {
			l.Lock()
			c.Wait()
			l.Unlock()
		})
		s.Go("signal", func(*schedtest.Actor) { c.Signal() })
	})
	if err != nil {
		t.Fatal(err)
	}
	// The signal runs after Wait joined and before Unlock returned.
	if _, err := m.Explore(schedtest.Options{Schedule: "0,0,0,1,1,0,0,0"}); err != nil {
		t.Error(err)
	}
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "deadlock") {
		t.Errorf("expected a lost signal, got %v", err)
	}
}

// nestedLock is a Locker whose Unlock waits on another condition.
type nestedLock struct {
	sync.Mutex
	c      *sync.Cond
	before *atomic.Bool
}

func (l *nestedLock) Unlock() {
	l.c.L.Lock()
	if l.before != nil {
		// Split the step before the nested Wait starts.
		l.before.Store(true)
	}
	l.c.Wait()
	l.c.L.Unlock()
	l.Mutex.Unlock()
}

// goexitLock is a Locker whose Unlock ends the actor.
type goexitLock struct{ sync.Mutex }

func (l *goexitLock) Unlock() { runtime.Goexit() }

// TestCondUnlockLimits checks that the model refuses a Locker that leaves
// an actor on two wait lists or on one after it ended.
func TestCondUnlockLimits(t *testing.T) {
	for _, tc := range []struct {
		want  string
		setup func(*schedtest.Scenario)
	}{
		{"Cond.Wait before the Locker.Unlock", func(s *schedtest.Scenario) {
			var l sync.Locker = &nestedLock{c: sync.NewCond(new(sync.RWMutex))}
			c := sync.NewCond(l)
			s.Go("waiter", func(*schedtest.Actor) { l.Lock(); c.Wait() })
		}},
		{"Cond.Wait before the Locker.Unlock", func(s *schedtest.Scenario) {
			l := &nestedLock{c: sync.NewCond(new(sync.Mutex)), before: new(atomic.Bool)}
			c := sync.NewCond(l)
			s.Go("waiter", func(*schedtest.Actor) { l.Lock(); c.Wait() })
		}},
		{"an actor ended in the Locker.Unlock", func(s *schedtest.Scenario) {
			var l sync.Locker = new(goexitLock)
			c := sync.NewCond(l)
			s.Go("waiter", func(*schedtest.Actor) { l.Lock(); c.Wait() })
		}},
	} {
		m, err := schedtest.Compile(tc.setup)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Explore(schedtest.Options{}); !errors.As(err, new(schedtest.Limitation)) || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("want a limitation with %q, got %v", tc.want, err)
		}
	}
}

func lockerAssertion(l sync.Locker, concrete bool) string {
	return catchPanic(func() {
		if concrete {
			_ = l.(*sync.Mutex)
		} else {
			_ = l.(interface{ TryLock() bool })
		}
	}).(error).Error()
}

func TestRLockerAssertion(t *testing.T) {
	l := new(sync.RWMutex).RLocker()
	want := [2]string{lockerAssertion(l, false), lockerAssertion(l, true)}
	m, err := schedtest.CompileCase(want, func(s *schedtest.Scenario, want [2]string) {
		s.Go("assert", func(*schedtest.Actor) {
			var rw sync.RWMutex
			for i, msg := range want {
				if got := lockerAssertion(rw.RLocker(), i == 1); got != msg {
					panic(got)
				}
			}
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	m.Search(t, schedtest.Options{})
}
