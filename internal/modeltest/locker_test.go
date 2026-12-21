package modeltest

import (
	"os"
	"strings"
	"sync"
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
	}
	l := new(spinLock)
	return l, l
}

// TestLockerCalls checks that Lock and Unlock through a sync.Locker exclude
// each other for a Mutex, an RWMutex and a read locker against a writer.
func TestLockerCalls(t *testing.T) {
	for _, kind := range []string{"Mutex", "RWMutex", "RLocker", "custom"} {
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
		kind string
		loop bool
	}
	for _, kind := range []string{"RWMutex", "RLocker", "custom"} {
		t.Run(kind, func(t *testing.T) {
			for _, loop := range []bool{true, false} {
				m, err := schedtest.CompileCase(condCase{kind, loop}, func(s *schedtest.Scenario, cc condCase) {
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
				_, err = m.Explore(schedtest.Options{})
				if loop && err != nil {
					t.Fatal(err)
				}
				if !loop && (err == nil || !strings.Contains(err.Error(), "deadlock")) {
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

// TestCondBlockingUnlock checks that a Locker whose Unlock is a scheduling
// point fails as a model limitation in Cond.Wait.
func TestCondBlockingUnlock(t *testing.T) {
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
	if _, err := m.Explore(schedtest.Options{}); err == nil || !strings.Contains(err.Error(), "Unlock blocked inside Cond.Wait") {
		t.Fatal(err)
	}
}
