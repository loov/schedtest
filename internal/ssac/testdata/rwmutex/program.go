package rwmutex

import (
	"sync"

	st "github.com/loov/schedtest"
)

type lock = sync.RWMutex

// Readers can overlap until the writer announces itself. Once it does,
// new readers must wait, even while the old readers finish.
func Readers(s *st.Scenario) {
	var mu lock
	s.Group("reader", 2, func(a *st.Actor) {
		mu.RLock()
		defer mu.RUnlock()
		a.Step("hold")
	})
	s.Go("writer", func(a *st.Actor) {
		mu.Lock()
		defer mu.Unlock()
		a.Step("write")
	})
}

func read[T ~int](mu *lock, v *T, a *st.Actor) T {
	mu.RLock()
	defer mu.RUnlock()
	before := *v
	a.Step("read")
	return *v - before
}

// Only the writer uses the ordinary Mutex. Its deferred release must
// leave the reader count of the other lock alone.
func Mixed(s *st.Scenario) {
	var serial sync.Mutex
	var mu lock
	var value, change int
	s.Go("write", func(a *st.Actor) {
		serial.Lock()
		defer serial.Unlock()
		mu.Lock()
		value++
		a.Step("halfway")
		value++
		mu.Unlock()
	})
	s.Go("read", func(a *st.Actor) { change = read(&mu, &value, a) })
	s.Invariant(func() bool { return change == 0 })
}

// Releasing the inner read lock must preserve the outer one. A writer
// on a different lock must still run.
func Nested(s *st.Scenario) {
	var first, second sync.RWMutex
	s.Go("reader", func(a *st.Actor) {
		first.RLock()
		defer first.RUnlock()
		first.RLock()
		first.RUnlock()
		second.RLock()
		defer second.RUnlock()
		a.Step("hold")
	})
	s.Go("writer", func(*st.Actor) { second.Lock(); second.Unlock() })
}

// Recursive blocks when a writer announces itself between the two
// RLock calls. The writer needs the first read lock released, while the
// reader cannot acquire the second until the writer runs.
func Recursive(s *st.Scenario) {
	var mu lock
	s.Go("reader", func(a *st.Actor) {
		mu.RLock()
		defer mu.RUnlock()
		a.Step("hold")
		mu.RLock()
		mu.RUnlock()
	})
	s.Go("writer", func(*st.Actor) { mu.Lock(); mu.Unlock() })
}

func WrongRead(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("mixed", func(*st.Actor) { mu.Lock(); mu.RUnlock() })
}

func WrongWrite(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("mixed", func(*st.Actor) { mu.RLock(); defer mu.Unlock() })
}

func Twice(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("reader", func(*st.Actor) { mu.RLock(); defer mu.RUnlock(); mu.RUnlock() })
}

func Foreign(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("take", func(*st.Actor) { mu.RLock() })
	s.Go("drop", func(*st.Actor) { mu.RUnlock() })
}

func Conditional(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("read", func(a *st.Actor) {
		mu.RLock()
		if a.Choose("again", 2) != 0 {
			mu.RLock()
		}
		mu.RUnlock()
		mu.RUnlock()
	})
}

func Different(s *st.Scenario) {
	var x, y sync.RWMutex
	s.Go("wrong", func(*st.Actor) { x.RLock(); y.RUnlock() })
}

func TryRead(s *st.Scenario) {
	var mu lock
	s.Go("try", func(*st.Actor) {
		if mu.TryRLock() {
			mu.RUnlock()
		}
	})
}

func TryWrite(s *st.Scenario) {
	var mu lock
	s.Go("try", func(*st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

func Setup(s *st.Scenario) {
	var mu lock
	mu.RLock()
	s.Go("release", func(*st.Actor) { mu.RUnlock() })
}

func Loop(s *st.Scenario) {
	var mu lock
	s.Go("loop", func(*st.Actor) {
		for range 2 {
			mu.RLock()
			mu.RUnlock()
		}
	})
}

func Symmetric(s *st.Scenario) {
	var mu lock
	slots := make([]int, 2)
	s.Group("worker", 2, func(a *st.Actor) {
		mu.Lock()
		slots[a.Index()]++
		mu.Unlock()
	})
	st.Lanes(s, 0, slots)
}

func DeferredTry(s *st.Scenario) {
	var mu lock
	s.Go("try", func(*st.Actor) { defer mu.TryRLock() })
}

func DeferredRead(s *st.Scenario) {
	var mu lock
	s.Go("read", func(*st.Actor) { defer mu.RLock() })
}

func DeferredWrite(s *st.Scenario) {
	var mu lock
	s.Go("write", func(*st.Actor) { defer mu.Lock() })
}

// A writer can announce itself between two readers. Recording the
// announcement as a successful lock would hide the outstanding reads.
func SharedField(s *st.Scenario) {
	var state struct {
		mu sync.RWMutex
		n  int
	}
	s.Group("reader", 2, func(a *st.Actor) {
		state.mu.RLock()
		defer state.mu.RUnlock()
		before := state.n
		a.Step("hold")
		if state.n != before {
			panic("writer ran during read")
		}
	})
	s.Go("writer", func(*st.Actor) {
		state.mu.Lock()
		defer state.mu.Unlock()
		state.n++
	})
}
