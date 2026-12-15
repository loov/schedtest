package schedtest_test

import (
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
