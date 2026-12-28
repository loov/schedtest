package trylock

import (
	"sync"
	"sync/atomic"

	st "github.com/loov/schedtest"
)

type lock = sync.Mutex
type gate = sync.RWMutex

func take[T ~int](mu *lock, value *T) {
	if !mu.TryLock() {
		return
	}
	defer mu.Unlock()
	*value++
}

func Plain(s *st.Scenario) {
	var mu lock
	var n int
	s.Go("holder", func(*st.Actor) { mu.Lock(); n++; mu.Unlock() })
	s.Go("try", func(*st.Actor) { take(&mu, &n) })
	s.Invariant(func() bool { return n <= 2 })
}

// A writer can make TryRLock fail while the first reader still holds
// the lock. With no TryLock, writers have no extra internal phases.
func Read(s *st.Scenario) {
	var mu gate
	s.Go("reader", func(a *st.Actor) {
		mu.RLock()
		a.Step("held")
		mu.RUnlock()
	})
	s.Go("writer", func(*st.Actor) { mu.Lock(); mu.Unlock() })
	s.Go("try", func(a *st.Actor) {
		if mu.TryRLock() {
			defer mu.RUnlock()
			a.Step("read")
		}
	})
}

// Either writer can reserve the writer mutex first. In the gap between
// reserving it and announcing, the other writer fails but a reader can
// enter. Unlock opens a second gap after the writer stores true.
func Windows(s *st.Scenario) {
	var mu gate
	var entered atomic.Bool
	s.Go("write", func(*st.Actor) { mu.Lock(); entered.Store(true); mu.Unlock() })
	s.Go("observe", func(a *st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
			return
		}
		if mu.TryRLock() {
			before := !entered.Load()
			mu.RUnlock()
			if before {
				a.Step("before")
			} else {
				a.Step("after")
			}
		}
	})
}

// A reader can enter while TryLock owns the writer mutex. A failed
// attempt then needs another step to release the writer mutex.
func FailedWrite(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("read", func(a *st.Actor) {
		mu.RLock()
		a.Step("read")
		mu.RUnlock()
	})
	s.Go("write", func(a *st.Actor) {
		if !mu.TryLock() {
			a.Step("miss")
			return
		}
		defer mu.Unlock()
		a.Step("write")
	})
}

// The first deferred release can run immediately after Step, while
// Store needs a gap. The second release follows a visible unlock on
// both paths. A probe on a different lock enables both gaps.
func Join(s *st.Scenario) {
	var outer, inner sync.Mutex
	var mark atomic.Bool
	s.Go("holder", func(a *st.Actor) {
		outer.Lock()
		defer outer.Unlock()
		inner.Lock()
		defer inner.Unlock()
		if a.Choose("path", 2) == 0 {
			a.Step("pause")
		} else {
			mark.Store(true)
		}
	})
	s.Go("probe", func(*st.Actor) {
		if outer.TryLock() {
			outer.Unlock()
		}
	})
}

func Unchecked(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("try", func(*st.Actor) {
		mu.TryLock()
		mu.Unlock()
	})
}

func FailureBranch(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("try", func(*st.Actor) {
		if !mu.TryRLock() {
			mu.RUnlock()
		}
	})
}

func WrongMode(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("try", func(*st.Actor) {
		if mu.TryLock() {
			defer mu.RUnlock()
		}
	})
}

func DeferredFailure(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("try", func(*st.Actor) {
		if !mu.TryLock() {
			defer mu.Unlock()
		}
	})
}

func WrongReceiver(s *st.Scenario) {
	var x, y sync.Mutex
	s.Go("try", func(*st.Actor) {
		if x.TryLock() {
			y.Unlock()
		}
	})
}

func AfterJoin(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("try", func(a *st.Actor) {
		if mu.TryRLock() {
			a.Step("held")
		}
		mu.RUnlock()
	})
}

func Duplicate(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("try", func(*st.Actor) {
		if mu.TryRLock() {
			defer mu.RUnlock()
			mu.RUnlock()
		}
	})
}

func Loop(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("try", func(*st.Actor) {
		for range 2 {
			if mu.TryLock() {
				mu.Unlock()
			}
		}
	})
}

// Retesting the same result after a release cannot grant the lock again.
func Stale(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("try", func(*st.Actor) {
		ok := mu.TryLock()
		if ok {
			mu.Unlock()
		}
		if ok {
			mu.Unlock()
		}
	})
}

// An intervening read release can consume the original lock. The
// delayed branch cannot reestablish ownership of both read locks.
func Consumed(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("try", func(*st.Actor) {
		mu.RLock()
		ok := mu.TryRLock()
		mu.RUnlock()
		if ok {
			mu.RUnlock()
			mu.RUnlock()
		}
	})
}

func Transfer(s *st.Scenario) {
	var mu sync.Mutex
	ch := make(chan int, 1)
	s.Go("send", func(*st.Actor) {
		if mu.TryLock() {
			ch <- 1
			mu.Unlock()
		}
	})
}

func Condition(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	s.Go("signal", func(*st.Actor) { c.Signal() })
	s.Go("try", func(*st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

func Symmetric(s *st.Scenario) {
	var mu sync.Mutex
	slots := make([]int, 2)
	s.Group("worker", 2, func(a *st.Actor) {
		if mu.TryLock() {
			slots[a.Index()]++
			mu.Unlock()
		}
	})
	st.Lanes(s, 0, slots)
}

// A length observation after Step can be interleaved with an unlock.
// Reading the capacity after Step leaves the release in the same step.
func Observe(s *st.Scenario) {
	var mu sync.Mutex
	ch := make(chan int, 1)
	var n int
	s.Go("holder", func(a *st.Actor) {
		mu.Lock()
		if a.Choose("observe", 2) == 0 {
			n = len(ch)
		} else {
			n = cap(ch)
		}
		mu.Unlock()
	})
	s.Go("probe", func(*st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
	s.Invariant(func() bool { return n <= 1 })
}

func MustHold(s *st.Scenario) {
	var mu sync.Mutex
	var n int
	s.Go("hold", func(a *st.Actor) {
		if !mu.TryLock() {
			a.Fatal("busy")
		}
		n++
		mu.Unlock()
	})
	s.Invariant(func() bool { return n <= 1 })
}

// The third actor guarantees a wakeup even if TryLock fails.
func WaitReady(s *st.Scenario) {
	var mu sync.Mutex
	c := sync.NewCond(&mu)
	var ready bool
	s.Go("wait", func(*st.Actor) {
		mu.Lock()
		defer mu.Unlock()
		for !ready {
			c.Wait()
		}
	})
	s.Go("try", func(*st.Actor) {
		if mu.TryLock() {
			ready = true
			c.Signal()
			mu.Unlock()
		}
	})
	s.Go("open", func(*st.Actor) {
		mu.Lock()
		ready = true
		c.Broadcast()
		mu.Unlock()
	})
}

func ReaderCondition(s *st.Scenario) {
	var rw sync.RWMutex
	c := sync.NewCond(rw.RLocker())
	s.Go("wait", func(*st.Actor) { rw.RLock(); c.Wait(); rw.RUnlock() })
	s.Go("try", func(*st.Actor) {
		if rw.TryLock() {
			c.Signal()
			rw.Unlock()
		}
	})
}

// A writer may have reserved the internal mutex without having
// acquired the write lock. Readers can still enter in that interval.
func TryShared(s *st.Scenario) {
	var rw sync.RWMutex
	var n int
	s.Go("hold", func(*st.Actor) {
		rw.Lock()
		n++
		rw.Unlock()
	})
	s.Go("try", func(*st.Actor) {
		if rw.TryRLock() {
			defer rw.RUnlock()
			if n > 1 {
				panic("invalid read")
			}
		} else if rw.TryLock() {
			n++
			rw.Unlock()
		}
	})
	s.Invariant(func() bool { return n <= 2 })
}

// Even a failed write attempt needs to release its reservation
// while an overlapping reader keeps the writer out.
func TryWhileRead(s *st.Scenario) {
	var rw sync.RWMutex
	var n int
	s.Go("read", func(*st.Actor) {
		rw.RLock()
		before := n
		if before != n {
			panic("changed under read lock")
		}
		rw.RUnlock()
	})
	s.Go("write", func(*st.Actor) {
		if rw.TryLock() {
			defer rw.Unlock()
			n++
		}
	})
}
