package mutex

import (
	"sync"
	"sync/atomic"

	"github.com/loov/schedtest"
)

type condition = sync.Cond

func await[T ~bool](c *condition, ready *T) {
	for !*ready {
		c.Wait()
	}
}
func notify(c *condition) { c.Signal() }

func Signals(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var ready bool
	s.Group("wait", 2, func(*schedtest.Actor) {
		mu.Lock()
		await(c, &ready)
		mu.Unlock()
	})
	s.Go("signal", func(*schedtest.Actor) {
		mu.Lock()
		ready = true
		notify(c)
		notify(c)
		mu.Unlock()
	})
}

func Broadcast(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var open bool
	s.Group("wait", 2, func(*schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		for !open {
			c.Wait()
		}
	})
	s.Go("open", func(*schedtest.Actor) {
		mu.Lock()
		open = true
		c.Broadcast()
		mu.Unlock()
	})
}

func Recheck(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var open bool
	s.Go("wait", func(*schedtest.Actor) {
		mu.Lock()
		for !open {
			c.Wait()
		}
		mu.Unlock()
	})
	s.Go("notify", func(*schedtest.Actor) {
		c.Signal()
		mu.Lock()
		open = true
		c.Signal()
		mu.Unlock()
	})
}

func UnlockedWait(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(*schedtest.Actor) { c.Wait() })
}
func ConditionalWait(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(a *schedtest.Actor) {
		if a.Choose("lock", 2) != 0 {
			mu.Lock()
		}
		c.Wait()
	})
}
func RebindCond(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("change", func(*schedtest.Actor) { c = sync.NewCond(&mu) })
	s.Go("notify", func(*schedtest.Actor) { c.Signal() })
}
func CondAlias(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	d := c
	s.Go("wait", func(*schedtest.Actor) { mu.Lock(); c.Wait(); mu.Unlock() })
	s.Go("notify", func(*schedtest.Actor) { d.Signal() })
}
func DifferentLock(s *schedtest.Scenario) {
	var mu, other sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(*schedtest.Actor) { other.Lock(); c.Wait() })
}
func RWCond(s *schedtest.Scenario) {
	var mu sync.RWMutex
	c := sync.NewCond(&mu)
	s.Go("notify", func(*schedtest.Actor) { c.Signal() })
}
func CondGap(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var ready atomic.Bool
	s.Go("wait", func(*schedtest.Actor) {
		mu.Lock()
		if !ready.Load() {
			c.Wait()
		}
		mu.Unlock()
	})
	s.Go("wake", func(*schedtest.Actor) {
		mu.Lock()
		ready.Store(true)
		c.Broadcast()
		mu.Unlock()
	})
}

func SignalGap(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var ready bool
	s.Go("wait", func(*schedtest.Actor) {
		mu.Lock()
		if !ready {
			notify(c)
			c.Wait()
		}
		mu.Unlock()
	})
	s.Go("wake", func(*schedtest.Actor) {
		mu.Lock()
		ready = true
		c.Signal()
		mu.Unlock()
	})
}

func ChangeLocker(s *schedtest.Scenario) {
	var mu, other sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("change", func(*schedtest.Actor) { c.L = &other })
}

// Conditions with the same locker must keep separate sets of waiters.
func Distinct(s *schedtest.Scenario) {
	var mu sync.Mutex
	ready, other := sync.NewCond(&mu), sync.NewCond(&mu)
	var open bool
	s.Go("wait", func(*schedtest.Actor) {
		mu.Lock()
		if !open {
			ready.Wait()
		}
		if !open {
			panic("wrong condition")
		}
		mu.Unlock()
	})
	s.Go("noise", func(*schedtest.Actor) { other.Signal() })
	s.Go("open", func(*schedtest.Actor) { mu.Lock(); open = true; ready.Signal(); mu.Unlock() })
}

func LoopCondAlias(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	for range 2 {
		alias := c
		s.Go("notify", func(*schedtest.Actor) { alias.Signal() })
	}
}

func DoubleUnlock(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(*schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		mu.Unlock()
		c.Wait()
	})
}

func FreshLoop(s *schedtest.Scenario) {
	var mu sync.Mutex
	for range 2 {
		c := sync.NewCond(&mu)
		s.Go("notify", func(*schedtest.Actor) { c.Signal() })
	}
}

type gate struct {
	mu           sync.Mutex
	ready, other condition
	open         bool
}

func newGate() *gate {
	g := new(gate)
	g.ready.L = &g.mu
	g.other.L = &g.mu
	return g
}

func (g *gate) wait() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for !g.open {
		g.ready.Wait()
	}
}

func FieldWait(s *schedtest.Scenario) {
	g := newGate()
	s.Group("wait", 2, func(*schedtest.Actor) { g.wait() })
	s.Go("open", func(*schedtest.Actor) {
		g.mu.Lock()
		g.open = true
		g.ready.Broadcast()
		g.mu.Unlock()
	})
}

func FieldNoise(s *schedtest.Scenario) {
	g := newGate()
	s.Go("wait", func(*schedtest.Actor) {
		g.mu.Lock()
		if !g.open {
			g.ready.Wait()
		}
		if !g.open {
			panic("wrong condition")
		}
		g.mu.Unlock()
	})
	s.Go("noise", func(*schedtest.Actor) { notify(&g.other) })
	s.Go("open", func(*schedtest.Actor) { g.mu.Lock(); g.open = true; g.ready.Signal(); g.mu.Unlock() })
}

func UnboundField(s *schedtest.Scenario) {
	var g gate
	s.Go("use", func(*schedtest.Actor) { g.ready.Signal() })
}

func ReboundField(s *schedtest.Scenario) {
	g := newGate()
	var mu sync.Mutex
	g.ready.L = &mu
	s.Go("use", func(*schedtest.Actor) { g.ready.Signal() })
}

func AssignFieldInActor(s *schedtest.Scenario) {
	g := newGate()
	s.Go("use", func(*schedtest.Actor) { g.ready.L = &g.mu })
}

func FieldWrongMutex(s *schedtest.Scenario) {
	g := newGate()
	var mu sync.Mutex
	s.Go("wait", func(*schedtest.Actor) { mu.Lock(); g.ready.Wait(); mu.Unlock() })
}

// The reader can wait or unlock and retry on separate back edges.
// Both broadcasts run with the same lock held, but the second one
// still permits a scheduling choice before it clears the waiters.
func Drain(s *schedtest.Scenario) {
	var mu sync.Mutex
	ready, space := sync.NewCond(&mu), sync.NewCond(&mu)
	var written, read int
	s.Go("writer", func(*schedtest.Actor) {
		for range 2 {
			mu.Lock()
			for written != read {
				space.Wait()
			}
			written++
			ready.Broadcast()
			mu.Unlock()
		}
	})
	s.Go("reader", func(*schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		for read < 2 {
			if read == written {
				ready.Wait()
			} else {
				read++
				space.Broadcast()
				if read == 2 {
					ready.Broadcast()
					return
				}
				mu.Unlock()
				mu.Lock()
			}
		}
	})
	s.Invariant(func() bool { return read <= written && written-read <= 1 })
}

func LostLock(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("wait", func(*schedtest.Actor) {
		mu.Lock()
		for range 2 {
			c.Wait()
			mu.Unlock()
		}
	})
}

func MixedGap(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("notify", func(a *schedtest.Actor) {
		if a.Choose("send", 2) > 0 {
			c.Broadcast()
		}
		c.Broadcast()
	})
}

func LockerWait(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var ready bool
	s.Go("wait", func(*schedtest.Actor) {
		l := c.L
		l.Lock()
		defer l.Unlock()
		for !ready {
			c.Wait()
		}
	})
	s.Go("open", func(*schedtest.Actor) {
		c.L.Lock()
		ready = true
		c.Broadcast()
		c.L.Unlock()
	})
}

func (g *gate) throughLocker() {
	g.ready.L.Lock()
	defer g.ready.L.Unlock()
	for !g.open {
		g.ready.Wait()
	}
}

func FieldLockerWait(s *schedtest.Scenario) {
	g := newGate()
	s.Group("wait", 2, func(*schedtest.Actor) { g.throughLocker() })
	s.Go("open", func(*schedtest.Actor) {
		g.mu.Lock()
		g.open = true
		g.ready.Broadcast()
		g.mu.Unlock()
	})
}

func MixedCondLocks(s *schedtest.Scenario) {
	var rw sync.RWMutex
	r, w := sync.NewCond(rw.RLocker()), sync.NewCond(&rw)
	s.Go("reader", func(a *schedtest.Actor) {
		r.L.Lock()
		a.Step("held")
		r.L.Unlock()
	})
	s.Go("writer", func(*schedtest.Actor) {
		w.L.Lock()
		defer w.L.Unlock()
		r.Signal()
	})
}

func WaitWriterWithReadLock(s *schedtest.Scenario) {
	var rw sync.RWMutex
	c := sync.NewCond(&rw)
	s.Go("wait", func(*schedtest.Actor) { rw.RLock(); c.Wait(); rw.RUnlock() })
}

func WaitReaderWithWriteLock(s *schedtest.Scenario) {
	var rw sync.RWMutex
	c := sync.NewCond(rw.RLocker())
	s.Go("wait", func(*schedtest.Actor) { rw.Lock(); c.Wait(); rw.Unlock() })
}

func RWReady(s *schedtest.Scenario) {
	var rw sync.RWMutex
	c := sync.NewCond(&rw)
	var ready bool
	s.Go("wait", func(*schedtest.Actor) {
		c.L.Lock()
		for !ready {
			c.Wait()
		}
		c.L.Unlock()
	})
	s.Go("open", func(*schedtest.Actor) {
		rw.Lock()
		ready = true
		c.Signal()
		rw.Unlock()
	})
	s.Go("read", func(a *schedtest.Actor) {
		rw.RLock()
		a.Step("held")
		rw.RUnlock()
	})
}
func ReaderReady(s *schedtest.Scenario) {
	var rw sync.RWMutex
	c := sync.NewCond(rw.RLocker())
	var ready bool
	s.Group("wait", 2, func(*schedtest.Actor) {
		c.L.Lock()
		defer c.L.Unlock()
		for !ready {
			c.Wait()
		}
	})
	s.Go("open", func(*schedtest.Actor) {
		rw.Lock()
		ready = true
		c.Broadcast()
		rw.Unlock()
	})
}

// Both callbacks go through immutable setup parameters. Keep the two
// function reads separate from the reads of the condition itself.
func condCallbacks[F ~func(*condition)](s *schedtest.Scenario, wait, signal F) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var ready bool
	s.Go("wait", func(*schedtest.Actor) {
		mu.Lock()
		if !ready {
			wait(c)
		}
		mu.Unlock()
	})
	s.Go("wake", func(*schedtest.Actor) {
		mu.Lock()
		ready = true
		signal(c)
		mu.Unlock()
	})
}

func MethodWait(s *schedtest.Scenario) {
	condCallbacks(s, (*condition).Wait, (*condition).Signal)
}

func ReplaceSignal(s *schedtest.Scenario) {
	swapSignal(s, (*condition).Signal)
}

func swapSignal(s *schedtest.Scenario, notify func(*condition)) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("swap", func(*schedtest.Actor) { notify = (*condition).Broadcast })
	s.Go("wake", func(*schedtest.Actor) { notify(c) })
}

func checkClosed(ch <-chan int) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// A default arm acts. A closed receive does not. Keep both paths to
// Wait possible by closing the channel before acquiring the lock.
func SelectWait(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	done := make(chan int)
	var ready bool
	s.Go("wait", func(*schedtest.Actor) {
		mu.Lock()
		closed := checkClosed(done)
		if !ready {
			c.Wait()
		}
		if !closed && !ready {
			panic("lost wakeup")
		}
		mu.Unlock()
	})
	s.Go("wake", func(*schedtest.Actor) {
		close(done)
		mu.Lock()
		ready = true
		c.Broadcast()
		mu.Unlock()
	})
}

// Both registrations have interchangeable actors. The second group
// waits at a nonzero offset in the condition's waiter bitmap.
func BroadcastGroups(s *schedtest.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var ready bool
	s.Group("open", 2, func(*schedtest.Actor) {
		mu.Lock()
		ready = true
		c.Broadcast()
		mu.Unlock()
	})
	s.Group("wait", 2, func(*schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		await(c, &ready)
	})
}

// Both pairs use the same actor bodies and lock. A signal belongs to
// the condition constructed in the matching iteration only.
func LoopWaiters(s *schedtest.Scenario) {
	var mu sync.Mutex
	for range 2 {
		c := sync.NewCond(&mu)
		var ready bool
		s.Go("wait", func(*schedtest.Actor) {
			mu.Lock()
			if !ready {
				c.Wait()
			}
			if !ready {
				panic("woke another waiter")
			}
			mu.Unlock()
		})
		s.Go("notify", func(*schedtest.Actor) {
			mu.Lock()
			ready = true
			c.Signal()
			mu.Unlock()
		})
	}
}
