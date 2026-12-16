package schedtest_test

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/loov/schedtest"
)

// TestMailbox checks both orders of a send and a blocking receive.
// Removing Signal leaves a receiver asleep when the send happens second.
func TestMailbox(t *testing.T) {
	delivered := 0
	stats := schedtest.Search(t, schedtest.Options{}, func(r *schedtest.Run) {
		cond := sync.NewCond(new(sync.Mutex))
		var sent, received, stopped bool

		r.Go(func(a *schedtest.Actor) {
			if !a.Step("receive") {
				return
			}
			cond.L.Lock()
			defer cond.L.Unlock()
			for !sent && !stopped {
				cond.Wait()
			}
			received = sent
			if received {
				delivered++
			}
		})
		r.Go(func(a *schedtest.Actor) {
			if a.Step("send") {
				cond.L.Lock()
				sent = true
				cond.Signal()
				cond.L.Unlock()
			}
		})

		r.State = func(s *schedtest.State) {
			s.Add("sent", sent)
			s.Add("received", received)
		}
		r.Check = func() error {
			if received && !sent {
				return fmt.Errorf("received before send")
			}
			return nil
		}
		r.Nudge = cond.Broadcast
		r.Stop = func() {
			cond.L.Lock()
			stopped = true
			cond.Broadcast()
			cond.L.Unlock()
		}
	})
	if !stats.Complete || stats.Runs != 2 || delivered != 2 {
		t.Fatalf("expected delivery in both orders, got %d deliveries, %+v", delivered, stats)
	}
}

type splitCounter struct {
	mu sync.Mutex
	n  int
}

// Add reads and writes under separate locks, so two calls can both read
// the old count.
func (c *splitCounter) Add() {
	c.mu.Lock()
	n := c.n
	c.mu.Unlock()

	c.mu.Lock()
	c.n = n + 1
	c.mu.Unlock()
}

// Compile prepares a scenario on the interpreted runner once, and Explore
// returns the failure instead of failing a test.
func ExampleCompile() {
	m, err := schedtest.Compile(func(s *schedtest.Scenario) {
		var c splitCounter
		done := 0
		s.Group("add", 2, func(*schedtest.Actor) {
			c.Add()
			done++
		})
		s.Invariant(func() bool { return c.n == done })
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	_, err = m.Explore(schedtest.Options{})
	var failure *schedtest.Failure
	if errors.As(err, &failure) {
		fmt.Println("replay:", schedtest.Schedule(failure.Reproducer()))
	}
	// Output:
	// replay: 0,0,1,1,1,0
}

// Two calls to a counter's Add(1) overlap. The second call starts later
// but returns first, with the total 1. Linearize finds the sequential
// order that explains both results.
func ExampleLinearize() {
	// addSequential is the specification: from a total, Add(delta) leads
	// to total+delta and returns it.
	addSequential := func(total, delta int64) (next, result int64) {
		return total + delta, total + delta
	}
	history := []schedtest.Operation[int64, int64]{
		{Start: 1, End: 4, Input: 1, Output: 2}, // Add(1) returned 2
		{Start: 2, End: 3, Input: 1, Output: 1}, // Add(1) returned 1
	}
	order, err := schedtest.Linearize(int64(0), history, addSequential)
	fmt.Println(order, err)
	// Output:
	// [1 0] <nil>
}
