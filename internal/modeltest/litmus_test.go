package modeltest

import (
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/loov/schedtest"
)

// twoWaiters steps while it holds the lock that Wait took again.
func twoWaiters(s *schedtest.Scenario, waiter, waker sync.Locker, limit int) {
	c := sync.NewCond(waiter)
	ready := false
	var inside atomic.Int32
	s.Group("waiter", 2, func(a *schedtest.Actor) {
		c.L.Lock()
		for !ready {
			c.Wait()
		}
		if inside.Add(1) > int32(limit) {
			a.Fatal("two inside")
		}
		a.Step("inside")
		inside.Add(-1)
		c.L.Unlock()
	})
	s.Go("waker", func(*schedtest.Actor) {
		waker.Lock()
		ready = true
		c.Broadcast()
		waker.Unlock()
	})
}

// TestLitmus lists small programs that go wrong in one of the schedules Go
// allows and requires the interpreter to find it, with every reduction. A
// program without a failure must pass.
func TestLitmus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		failure string
		setup   func(*schedtest.Scenario)
	}{
		{name: "two waiters on an RWMutex", setup: func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			twoWaiters(s, &mu, &mu, 1)
		}},
		{name: "two waiters on an RLocker", setup: func(s *schedtest.Scenario) {
			var mu sync.RWMutex
			twoWaiters(s, mu.RLocker(), &mu, 2)
		}},
		{name: "two waiters on a custom Locker", setup: func(s *schedtest.Scenario) {
			l := new(spinLock)
			twoWaiters(s, l, l, 1)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := schedtest.Compile(tc.setup)
			if err != nil {
				t.Fatal(err)
			}
			for _, opts := range []schedtest.Options{
				{},
				{Reduction: schedtest.ReductionPartialOrder},
				{Reduction: schedtest.ReductionDynamicOrder},
				{Reduction: schedtest.ReductionDPOR},
				{Auto: true},
			} {
				_, err := m.Explore(opts)
				if tc.failure == "" && err != nil || tc.failure != "" && (err == nil || !strings.Contains(err.Error(), tc.failure)) {
					t.Errorf("reduction %v, auto %v: want %q, got %v", opts.Reduction, opts.Auto, tc.failure, err)
				}
			}
		})
	}
}
