package mutex

import "github.com/loov/schedtest"

// MethodCounter has the same actor graph as Counter.
// Leave the registration in setup and move both pauses into a method.
func MethodCounter(s *schedtest.Scenario) {
	var c total
	s.Group("inc", 3, func(a *schedtest.Actor) { c.increment(a) })
	s.Invariant(func() bool { return c.n <= 3 })
}

func (c *total) increment(a *schedtest.Actor) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.n
	a.Step("update")
	c.n = n + 1
}

// LoopCounter registers the actors one at a time. Each gets the same
// label and a distinct continuation, and all share the counter.
func LoopCounter(s *schedtest.Scenario) {
	var c total
	for range 3 {
		s.Go("inc", func(a *schedtest.Actor) { c.increment(a) })
	}
	s.Invariant(func() bool { return c.n <= 3 })
}

// NestedReleases must drop the inner lock before reacquiring it,
// while the other actor remains blocked on the outer lock.
func NestedReleases(s *schedtest.Scenario) {
	var outer, inner total
	s.Go("nested", func(a *schedtest.Actor) {
		outer.mu.Lock()
		defer outer.mu.Unlock()
		inner.increment(a)
		inner.mu.Lock()
		inner.mu.Unlock()
	})
	s.Go("other", func(*schedtest.Actor) {
		outer.mu.Lock()
		outer.mu.Unlock()
	})
}
