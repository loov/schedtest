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
