package native_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/loov/schedtest/native"
)

// TestScenario checks that the scenario explores both possible orders of its
// actors.
func TestScenario(t *testing.T) {
	n := 0
	stats := native.Check(t, func(s *native.Scenario) {
		count := 0
		s.Group("add", 2, func(*native.Actor) { count++ })
		s.Invariant(func() bool { n++; return count <= 2 })
	}, native.Options{})
	if !stats.Complete || stats.Runs != 2 || n != 4 {
		t.Fatal(stats, n)
	}
}

// TestTimerCancellation checks that ending a replay prefix stops a timer
// callback at its next step.
func TestTimerCancellation(t *testing.T) {
	native.Check(t, func(s *native.Scenario) {
		s.AfterFunc("alarm", 0, func(a *native.Actor) { a.Step("later"); panic("ran cancelled operation") })
	}, native.Options{Schedule: "0"})
}

// TestMailbox checks both orders of a send and a blocking receive.
// Removing Signal leaves a receiver asleep when the send happens second.
func TestMailbox(t *testing.T) {
	delivered := 0
	stats := native.Search(t, func(r *native.Scheduler) {
		cond := sync.NewCond(new(sync.Mutex))
		var sent, received, stopped bool

		r.Go(func(a *native.Actor) {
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
		r.Go(func(a *native.Actor) {
			if a.Step("send") {
				cond.L.Lock()
				sent = true
				cond.Signal()
				cond.L.Unlock()
			}
		})

		r.State = func(s *native.State) {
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
	}, native.Options{})
	if !stats.Complete || stats.Runs != 2 || delivered != 2 {
		t.Fatalf("expected delivery in both orders, got %d deliveries, %+v", delivered, stats)
	}
}
