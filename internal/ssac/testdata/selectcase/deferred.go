package selectcase

import (
	"sync"

	st "github.com/loov/schedtest"
)

func finish[T any](c chan<- T, v T) {
	defer close(c)
	c <- v
}

// The sender can enqueue or initiate a handoff. Both leave a gap
// before the close at the end of the generic helper.
func DeferredHelper(s *st.Scenario) {
	ch := make(chan int, 1)
	s.Go("produce", func(*st.Actor) {
		alias := ch
		finish(alias, 42)
	})
	s.Go("read", func(*st.Actor) {
		if <-ch != 42 {
			panic("lost send")
		}
		if _, ok := <-ch; ok {
			panic("not closed")
		}
	})
}

func DeferredOnly(s *st.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { defer close(ch) })
	s.Go("read", func(*st.Actor) {
		if _, ok := <-ch; ok {
			panic("not closed")
		}
	})
}

func DeferredPanic(s *st.Scenario) {
	ch := make(chan int, 1)
	s.Go("close", func(*st.Actor) { defer close(ch); ch <- 42; panic("after send") })
}

func DeferredEarly(s *st.Scenario) {
	ch := make(chan int, 2)
	s.Go("close", func(*st.Actor) { finish(ch, 42); ch <- 7 })
}

func DeferredOther(s *st.Scenario) {
	ch := make(chan int)
	s.Go("send", func(*st.Actor) { ch <- 1 })
	s.Go("close", func(*st.Actor) { defer close(ch) })
}

func DeferredLater(s *st.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { defer close(ch) })
	s.Go("send", func(*st.Actor) { ch <- 1 })
}

func DeferredTwice(s *st.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { defer close(ch); defer close(ch) })
}

func DeferredMix(s *st.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { defer close(ch); close(ch) })
}

func DeferredLoop(s *st.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*st.Actor) {
		for range 2 {
			defer close(ch)
		}
	})
}

func DeferredNil(s *st.Scenario) {
	var ch chan int
	s.Go("close", func(*st.Actor) { defer close(ch) })
}

func DeferredRebind(s *st.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { defer close(ch); ch = nil })
}

func DeferredPointer(s *st.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { p := &ch; defer close(*p); *p = nil })
}

func DeferredClosure(s *st.Scenario) {
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { defer func() { close(ch) }() })
}

func DeferredOrder(s *st.Scenario) {
	var mu sync.Mutex
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { mu.Lock(); defer mu.Unlock(); defer close(ch) })
}

// TryLock makes the acquisition itself observable. Another actor can
// run between each pair of Lock, close, and Unlock.
func DeferredProbe(s *st.Scenario) {
	var mu sync.Mutex
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { mu.Lock(); defer mu.Unlock(); defer close(ch) })
	s.Go("try", func(*st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}
