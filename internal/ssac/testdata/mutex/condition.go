package mutex

import (
	"sync"

	st "github.com/loov/schedtest"
)

type condition = sync.Cond

func await[T ~bool](c *condition, ready *T) {
	for !*ready {
		c.Wait()
	}
}
func notify(c *condition) { c.Signal() }

func Signals(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var ready bool
	s.Group("wait", 2, func(*st.Actor) {
		mu.Lock()
		await(c, &ready)
		mu.Unlock()
	})
	s.Go("signal", func(*st.Actor) {
		mu.Lock()
		ready = true
		notify(c)
		notify(c)
		mu.Unlock()
	})
}

func Broadcast(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var open bool
	s.Group("wait", 2, func(*st.Actor) {
		mu.Lock()
		defer mu.Unlock()
		for !open {
			c.Wait()
		}
	})
	s.Go("open", func(*st.Actor) {
		mu.Lock()
		open = true
		c.Broadcast()
		mu.Unlock()
	})
}

func Recheck(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var open bool
	s.Go("wait", func(*st.Actor) {
		mu.Lock()
		for !open {
			c.Wait()
		}
		mu.Unlock()
	})
	s.Go("notify", func(*st.Actor) {
		c.Signal()
		mu.Lock()
		open = true
		c.Signal()
		mu.Unlock()
	})
}

func UnlockedWait(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(*st.Actor) { c.Wait() })
}
func ConditionalWait(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(a *st.Actor) {
		if a.Choose("lock", 2) != 0 {
			mu.Lock()
		}
		c.Wait()
	})
}
func RebindCond(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("change", func(*st.Actor) { c = sync.NewCond(&mu) })
	s.Go("notify", func(*st.Actor) { c.Signal() })
}
func CondAlias(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	d := c
	s.Go("wait", func(*st.Actor) { mu.Lock(); c.Wait(); mu.Unlock() })
	s.Go("notify", func(*st.Actor) { d.Signal() })
}
func DifferentLock(s *st.Scenario) {
	var mu, other sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(*st.Actor) { other.Lock(); c.Wait() })
}
func RWCond(s *st.Scenario) {
	var mu sync.RWMutex
	c := sync.NewCond(&mu)
	s.Go("notify", func(*st.Actor) { c.Signal() })
}
func CondGap(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(*st.Actor) { mu.Lock(); c.Signal(); c.Wait() })
}
func ChangeLocker(s *st.Scenario) {
	var mu, other sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("change", func(*st.Actor) { c.L = &other })
}

// Conditions with the same locker must keep separate sets of waiters.
func Distinct(s *st.Scenario) {
	var mu sync.Mutex
	ready, other := sync.NewCond(&mu), sync.NewCond(&mu)
	var open bool
	s.Go("wait", func(*st.Actor) {
		mu.Lock()
		if !open {
			ready.Wait()
		}
		if !open {
			panic("wrong condition")
		}
		mu.Unlock()
	})
	s.Go("noise", func(*st.Actor) { other.Signal() })
	s.Go("open", func(*st.Actor) { mu.Lock(); open = true; ready.Signal(); mu.Unlock() })
}

func LoopCondAlias(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	for range 2 {
		alias := c
		s.Go("notify", func(*st.Actor) { alias.Signal() })
	}
}

func DoubleUnlock(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(*st.Actor) {
		mu.Lock()
		defer mu.Unlock()
		mu.Unlock()
		c.Wait()
	})
}

func FreshLoop(s *st.Scenario) {
	var mu sync.Mutex
	for range 2 {
		c := sync.NewCond(&mu)
		s.Go("notify", func(*st.Actor) { c.Signal() })
	}
}
