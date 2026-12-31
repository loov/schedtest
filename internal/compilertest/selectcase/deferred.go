package selectcase

import (
	"sync"

	"github.com/loov/schedtest"
)

func finish[T any](c chan<- T, v T) {
	defer close(c)
	c <- v
}

// The sender can enqueue or initiate a handoff. Both leave a gap
// before the close at the end of the generic helper.
func DeferredHelper(s *schedtest.Scenario) {
	ch := make(chan int, 1)
	s.Go("produce", func(*schedtest.Actor) {
		alias := ch
		finish(alias, 42)
	})
	s.Go("read", func(*schedtest.Actor) {
		if <-ch != 42 {
			panic("lost send")
		}
		if _, ok := <-ch; ok {
			panic("not closed")
		}
	})
}

func DeferredOnly(s *schedtest.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { defer close(ch) })
	s.Go("read", func(*schedtest.Actor) {
		if _, ok := <-ch; ok {
			panic("not closed")
		}
	})
}

func DeferredPanic(s *schedtest.Scenario) {
	ch := make(chan int, 1)
	s.Go("close", func(*schedtest.Actor) { defer close(ch); ch <- 42; panic("after send") })
}

func DeferredEarly(s *schedtest.Scenario) {
	ch := make(chan int, 2)
	s.Go("close", func(*schedtest.Actor) { finish(ch, 42); ch <- 7 })
}

func DeferredOther(s *schedtest.Scenario) {
	ch := make(chan int)
	s.Go("send", func(*schedtest.Actor) { ch <- 1 })
	s.Go("close", func(*schedtest.Actor) { defer close(ch) })
}

func DeferredLater(s *schedtest.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { defer close(ch) })
	s.Go("send", func(*schedtest.Actor) { ch <- 1 })
}

func DeferredTwice(s *schedtest.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { defer close(ch); defer close(ch) })
}

func DeferredMix(s *schedtest.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { defer close(ch); close(ch) })
}

func DeferredLoop(s *schedtest.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) {
		for range 2 {
			defer close(ch)
		}
	})
}

func DeferredNil(s *schedtest.Scenario) {
	var ch chan int
	s.Go("close", func(*schedtest.Actor) { defer close(ch) })
}

func DeferredRebind(s *schedtest.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { defer close(ch); ch = nil })
}

func DeferredPointer(s *schedtest.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { p := &ch; defer close(*p); *p = nil })
}

func DeferredClosure(s *schedtest.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { defer func() { close(ch) }() })
}

func DeferredOrder(s *schedtest.Scenario) {
	var mu sync.Mutex
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { mu.Lock(); defer mu.Unlock(); defer close(ch) })
}

// TryLock makes the acquisition itself observable. Another actor can
// run between each pair of Lock, close, and Unlock.
func DeferredProbe(s *schedtest.Scenario) {
	var mu sync.Mutex
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { mu.Lock(); defer mu.Unlock(); defer close(ch) })
	s.Go("try", func(*schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}
