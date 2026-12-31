package rwmutex

import (
	"sync"

	"github.com/loov/schedtest"
)

// Readers can overlap until the writer announces itself. Once it does,
// new readers must wait, even while the old readers finish.
func Readers(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Group("reader", 2, func(a *schedtest.Actor) {
		mu.RLock()
		defer mu.RUnlock()
		a.Step("hold")
	})
	s.Go("writer", func(a *schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		a.Step("write")
	})
}

func read[T ~int](mu *sync.RWMutex, v *T, a *schedtest.Actor) T {
	mu.RLock()
	defer mu.RUnlock()
	before := *v
	a.Step("read")
	return *v - before
}

// Only the writer uses the ordinary Mutex. Its deferred release must
// leave the reader count of the other lock alone.
func Mixed(s *schedtest.Scenario) {
	var serial sync.Mutex
	var mu sync.RWMutex
	var value, change int
	s.Go("write", func(a *schedtest.Actor) {
		serial.Lock()
		defer serial.Unlock()
		mu.Lock()
		value++
		a.Step("halfway")
		value++
		mu.Unlock()
	})
	s.Go("read", func(a *schedtest.Actor) { change = read(&mu, &value, a) })
	s.Invariant(func() bool { return change == 0 })
}

// Releasing the inner read lock must preserve the outer one. A writer
// on a different lock must still run.
func Nested(s *schedtest.Scenario) {
	var first, second sync.RWMutex
	s.Go("reader", func(a *schedtest.Actor) {
		first.RLock()
		defer first.RUnlock()
		first.RLock()
		first.RUnlock()
		second.RLock()
		defer second.RUnlock()
		a.Step("hold")
	})
	s.Go("writer", func(*schedtest.Actor) { second.Lock(); second.Unlock() })
}

// Recursive blocks when a writer announces itself between the two
// RLock calls. The writer needs the first read lock released, while the
// reader cannot acquire the second until the writer runs.
func Recursive(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("reader", func(a *schedtest.Actor) {
		mu.RLock()
		defer mu.RUnlock()
		a.Step("hold")
		mu.RLock()
		mu.RUnlock()
	})
	s.Go("writer", func(*schedtest.Actor) { mu.Lock(); mu.Unlock() })
}

func WrongRead(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("mixed", func(*schedtest.Actor) { mu.Lock(); mu.RUnlock() })
}

func WrongWrite(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("mixed", func(*schedtest.Actor) { mu.RLock(); defer mu.Unlock() })
}

func Twice(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("reader", func(*schedtest.Actor) { mu.RLock(); defer mu.RUnlock(); mu.RUnlock() })
}

func Foreign(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("take", func(*schedtest.Actor) { mu.RLock() })
	s.Go("drop", func(*schedtest.Actor) { mu.RUnlock() })
}

func Conditional(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("read", func(a *schedtest.Actor) {
		mu.RLock()
		if a.Choose("again", 2) != 0 {
			mu.RLock()
		}
		mu.RUnlock()
		mu.RUnlock()
	})
}

func Different(s *schedtest.Scenario) {
	var x, y sync.RWMutex
	s.Go("wrong", func(*schedtest.Actor) { x.RLock(); y.RUnlock() })
}

func TryRead(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("try", func(*schedtest.Actor) {
		if mu.TryRLock() {
			mu.RUnlock()
		}
	})
}

func TryWrite(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("try", func(*schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

func Setup(s *schedtest.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	s.Go("release", func(*schedtest.Actor) { mu.RUnlock() })
}

func Loop(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("loop", func(*schedtest.Actor) {
		for range 2 {
			mu.RLock()
			mu.RUnlock()
		}
	})
}

func Symmetric(s *schedtest.Scenario) {
	var mu sync.RWMutex
	slots := make([]int, 2)
	s.Group("worker", 2, func(a *schedtest.Actor) {
		mu.Lock()
		slots[a.Index()]++
		mu.Unlock()
	})
	s.Lanes(0, slots)
}

func DeferredTry(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("try", func(*schedtest.Actor) { defer mu.TryRLock() })
}

func DeferredRead(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("read", func(*schedtest.Actor) { defer mu.RLock() })
}

func DeferredWrite(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("write", func(*schedtest.Actor) { defer mu.Lock() })
}

// A writer can announce itself between two readers. Recording the
// announcement as a successful lock would hide the outstanding reads.
func SharedField(s *schedtest.Scenario) {
	var state struct {
		mu sync.RWMutex
		n  int
	}
	s.Group("reader", 2, func(a *schedtest.Actor) {
		state.mu.RLock()
		defer state.mu.RUnlock()
		before := state.n
		a.Step("hold")
		if state.n != before {
			panic("writer ran during read")
		}
	})
	s.Go("writer", func(*schedtest.Actor) {
		state.mu.Lock()
		defer state.mu.Unlock()
		state.n++
	})
}

func under[T ~int](l sync.Locker, a *schedtest.Actor, v *T) T {
	l.Lock()
	defer l.Unlock()
	before := *v
	a.Step("held")
	return *v - before
}

// The reader and writer use the same underlying mutex through
// different interface values. Only two readers may overlap.
func LockerCalls(s *schedtest.Scenario) {
	var rw sync.RWMutex
	var n, delta int
	s.Go("reader", func(a *schedtest.Actor) {
		r := rw.RLocker()
		delta = under(r, a, &n)
	})
	s.Go("writer", func(*schedtest.Actor) {
		var w sync.Locker = &rw
		w.Lock()
		n++
		w.Unlock()
	})
	s.Invariant(func() bool { return delta == 0 })
}

func SharedReaders(s *schedtest.Scenario) {
	var rw sync.RWMutex
	s.Group("reader", 2, func(a *schedtest.Actor) {
		l := rw.RLocker()
		l.Lock()
		defer l.Unlock()
		a.Step("hold")
	})
	s.Go("writer", func(a *schedtest.Actor) {
		rw.Lock()
		defer rw.Unlock()
		a.Step("write")
	})
}

func lockPair(mu *sync.Mutex, a *schedtest.Actor) {
	var l sync.Locker = mu
	l.Lock()
	a.Step("pair")
	l.Unlock()
}

func BoxedMutex(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Group("locker", 2, func(a *schedtest.Actor) { lockPair(&mu, a) })
}

func WrongLocker(s *schedtest.Scenario) {
	var rw sync.RWMutex
	s.Go("wrong", func(*schedtest.Actor) { rw.RLocker().Lock(); rw.Unlock() })
}

func EscapeLocker(s *schedtest.Scenario) {
	var rw sync.RWMutex
	s.Go("escape", func(*schedtest.Actor) {
		if rw.RLocker() == nil {
			panic("nil")
		}
	})
}

func CapturedLockers(s *schedtest.Scenario) {
	var rw sync.RWMutex
	var n, delta int
	reader := rw.RLocker()
	alias := reader
	var writer sync.Locker = &rw
	s.Go("reader", func(a *schedtest.Actor) {
		delta = under(alias, a, &n)
	})
	s.Go("writer", func(*schedtest.Actor) {
		writer.Lock()
		n++
		writer.Unlock()
	})
	s.Invariant(func() bool { return delta == 0 })
}

func withLocker(s *schedtest.Scenario, l sync.Locker) {
	s.Go("worker", func(a *schedtest.Actor) {
		l.Lock()
		defer l.Unlock()
		a.Step("held")
	})
}

func DistinctLockers(s *schedtest.Scenario) {
	for range 2 {
		var mu sync.Mutex
		withLocker(s, &mu)
	}
}

func ReboundLocker(s *schedtest.Scenario) {
	var rw sync.RWMutex
	l := rw.RLocker()
	s.Go("read", func(*schedtest.Actor) { l.Lock(); l.Unlock() })
	l = &rw
}

func MutableLocker(s *schedtest.Scenario) {
	var rw sync.RWMutex
	l := rw.RLocker()
	s.Go("write", func(*schedtest.Actor) { l = &rw })
	s.Go("read", func(*schedtest.Actor) { l.Lock(); l.Unlock() })
}
