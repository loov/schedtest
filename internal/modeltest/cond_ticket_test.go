package modeltest

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

func TestCondNilLockerTicket(t *testing.T) {
	for n := range 4 {
		m, err := schedtest.CompileCase(n, func(s *schedtest.Scenario, n int) {
			var c sync.Cond
			var mu sync.Mutex
			ready := make(chan struct{})
			s.Go("waiter", func(a *schedtest.Actor) {
				for range 2 {
					panicProgram(a, nilText, func() { c.Wait() })
				}
				a.Step("keep tickets")
				c.L = &mu
				mu.Lock()
				close(ready)
				c.Wait()
				mu.Unlock()
			})
			s.Go("signal", func(*schedtest.Actor) {
				<-ready
				mu.Lock()
				if n == 0 {
					c.Broadcast()
				} else {
					for range n {
						c.Signal()
					}
				}
				mu.Unlock()
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if n == 1 || n == 2 {
			if err == nil || !strings.Contains(err.Error(), "deadlock") {
				t.Errorf("%d signals: expected deadlock, got %v", n, err)
			}
		} else if err != nil {
			t.Errorf("%d signals: %v", n, err)
		}
	}
}

// Older live tickets and abandoned tickets would need a single ordered
// queue. Refuse this case rather than consume a Signal out of order.
func TestCondNilLockerAfterWait(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		c := sync.NewCond(&mu)
		ready := make(chan struct{})
		s.Go("waiter", func(*schedtest.Actor) {
			mu.Lock()
			close(ready)
			c.Wait()
			mu.Unlock()
		})
		s.Go("replace", func(a *schedtest.Actor) {
			<-ready
			mu.Lock()
			c.L = nil
			panicProgram(a, nilText, func() { c.Wait() })
			c.L = &mu
			c.Signal()
			mu.Unlock()
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.Explore(schedtest.Options{})
	if !errors.As(err, new(schedtest.Limitation)) || !strings.Contains(err.Error(), "nil Cond.L") {
		t.Fatal(err)
	}
}

func TestCondTicketChoices(t *testing.T) {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var mu sync.Mutex
		var c sync.Cond
		s.Go("first", func(a *schedtest.Actor) {
			panicProgram(a, nilText, func() { c.Wait() })
			c.L = &mu
			mu.Lock()
			c.Wait()
			mu.Unlock()
		})
		s.Go("second", func(*schedtest.Actor) { mu.Lock(); c.Wait(); mu.Unlock() })
		s.Go("signal", func(*schedtest.Actor) { c.Signal(); c.Signal() })
	})
	if err != nil {
		t.Fatal(err)
	}
	st := m.Initial
	step := func(id int) {
		st = m.Resume(st, schedtest.Choice{Actor: id})
		if err := m.Check(st); err != nil {
			t.Fatal(err)
		}
	}
	for id := range 2 {
		for {
			if _, n := m.Offer(st, id); n == 0 {
				break
			}
			step(id)
		}
	}
	step(2)
	for _, want := range []int{1, 2} {
		if gate, n := m.Offer(st, 2); n != want {
			t.Fatalf("%s: got %d choices, want %d", gate, n, want)
		}
		step(2)
	}
}

type probeLocker struct {
	c      *sync.Cond
	action int
	locked bool
}

func (l *probeLocker) Lock() { l.locked = true }
func (l *probeLocker) Unlock() {
	l.locked = false
	switch l.action {
	case 1:
		panic("failed unlock")
	case 2:
		l.c.Signal()
	case 3:
		l.c.Broadcast()
	}
}

func TestCanCondWait(t *testing.T) {
	for kind, want := range []string{"invalid memory address", "failed unlock", "", "", "", "unlock of unlocked mutex", ""} {
		m, err := schedtest.CompileCase(kind, func(s *schedtest.Scenario, kind int) {
			var c sync.Cond
			l := &probeLocker{c: &c, action: kind}
			var mu sync.Mutex
			if kind >= 5 {
				c.L = &mu
			} else if kind != 0 {
				c.L = l
			}
			s.Go("waiter", func(*schedtest.Actor) {
				if kind == 6 {
					mu.Lock()
				}
				can := s.Can(func() bool { c.Wait(); return l.locked })
				if can != (kind == 2 || kind == 3) || l.locked {
					panic("wrong readiness or leaked probe lock")
				}
				if kind == 6 {
					mu.Unlock()
				}
				if can {
					c.Wait()
					if !l.locked {
						panic("did not reacquire")
					}
				}
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Explore(schedtest.Options{})
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("case %d: want %q, got %v", kind, want, err)
		}
	}
}

type countingLocker struct {
	c     *sync.Cond
	count func() int
}

func (l *countingLocker) Lock() {}

//schedtest:requires l.c.Waiters() == 1
//schedtest:ensures l.c.Waiters() == 0
func (l *countingLocker) Unlock() {
	if l.count() == 1 {
		l.c.Signal()
	}
}

func TestCanCountOwnWaiter(t *testing.T) {
	schedtest.Check(t, func(s *schedtest.Scenario) {
		var c sync.Cond
		c.L = &countingLocker{&c, func() int { return s.Waiters(&c) }}
		s.Go("waiter", func(*schedtest.Actor) {
			wait := func() bool {
				c.Wait()
				return s.Waiters(&c) == 0
			}
			if !s.Can(wait) || !wait() {
				panic("missing or stale waiter")
			}
		})
	}, schedtest.Options{})
}
