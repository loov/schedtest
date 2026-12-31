package setuplock

import (
	"sync"
	"sync/atomic"

	"github.com/loov/schedtest"
)

type lock = sync.Mutex

func publish[T ~int](mu *lock, value *T) {
	defer mu.Unlock()
	*value = 1
}

// Registration can precede the setup lock. Neither reader may enter
// before publish, even when both reach Lock before the publisher starts.
func Publish(s *schedtest.Scenario) {
	var state struct {
		mu lock
		n  int
	}
	s.Group("reader", 2, func(*schedtest.Actor) {
		state.mu.Lock()
		if state.n != 1 {
			panic("read before publish")
		}
		state.mu.Unlock()
	})
	p := &state.mu
	p.Lock()
	s.Go("publish", func(*schedtest.Actor) { publish(&state.mu, &state.n) })
}

// Each choice releases the same setup writer once. The later Lock and
// Unlock are an ordinary pair in both branches.
func Branch(s *schedtest.Scenario) {
	var mu sync.RWMutex
	mu.Lock()
	s.Go("release", func(a *schedtest.Actor) {
		if a.Choose("path", 2) == 0 {
			mu.Unlock()
		} else {
			a.Step("delay")
			mu.Unlock()
		}
		mu.Lock()
		mu.Unlock()
	})
	s.Go("reader", func(*schedtest.Actor) { mu.RLock(); mu.RUnlock() })
}

func reserve(s *schedtest.Scenario, mu *lock) {
	mu.Lock()
	s.Go("release", func(*schedtest.Actor) { mu.Unlock() })
}

// Two calls at one source site can own distinct setup locks.
func Fresh(s *schedtest.Scenario) {
	for range 2 {
		var mu sync.Mutex
		reserve(s, &mu)
		s.Go("take", func(*schedtest.Actor) { mu.Lock(); mu.Unlock() })
	}
}

// An actor can add and release its own read lock while the setup
// reader still blocks the writer. Either reader can finish first.
func Overlap(s *schedtest.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	s.Go("release", func(*schedtest.Actor) { mu.RUnlock() })
	s.Go("read", func(a *schedtest.Actor) {
		mu.RLock()
		a.Step("held")
		mu.RUnlock()
	})
	s.Go("write", func(*schedtest.Actor) { mu.Lock(); mu.Unlock() })
}

// Only holder tracking requires a pause between Store and the
// release when no actor attempts a try-lock.
func Store(s *schedtest.Scenario) {
	var mu sync.Mutex
	var ready atomic.Bool
	mu.Lock()
	s.Go("release", func(*schedtest.Actor) {
		ready.Store(true)
		mu.Unlock()
	})
	s.Go("take", func(*schedtest.Actor) {
		mu.Lock()
		if !ready.Load() {
			panic("missing store")
		}
		mu.Unlock()
	})
}

func Conflict(s *schedtest.Scenario) {
	var mu sync.Mutex
	reserve(s, &mu)
	s.Go("two", func(*schedtest.Actor) { defer mu.Unlock() })
}

func Group(s *schedtest.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	s.Group("drop", 2, func(*schedtest.Actor) { mu.RUnlock() })
}

func Repeated(s *schedtest.Scenario) {
	var mu sync.Mutex
	mu.Lock()
	for range 2 {
		s.Go("drop", func(*schedtest.Actor) { mu.Unlock() })
	}
}

func Duplicate(s *schedtest.Scenario) {
	var mu sync.Mutex
	mu.Lock()
	s.Go("drop", func(*schedtest.Actor) { defer mu.Unlock(); mu.Unlock() })
}

func Joined(s *schedtest.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	s.Go("drop", func(a *schedtest.Actor) {
		if a.Choose("release", 2) != 0 {
			mu.RUnlock()
		}
		mu.RUnlock()
	})
}

func WrongRead(s *schedtest.Scenario) {
	var mu sync.RWMutex
	mu.Lock()
	s.Go("drop", func(*schedtest.Actor) { mu.RUnlock() })
}

func WrongWrite(s *schedtest.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	s.Go("drop", func(*schedtest.Actor) { mu.Unlock() })
}

func Different(s *schedtest.Scenario) {
	var x, y sync.Mutex
	x.Lock()
	s.Go("drop", func(*schedtest.Actor) { y.Unlock() })
}

func Blocked(s *schedtest.Scenario) {
	var mu sync.Mutex
	mu.Lock()
	mu.Lock()
	s.Go("drop", func(*schedtest.Actor) { mu.Unlock() })
}

func TwoReaders(s *schedtest.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	mu.RLock()
	s.Go("drop", func(*schedtest.Actor) { mu.RUnlock() })
}

func SetupTry(s *schedtest.Scenario) {
	var mu sync.Mutex
	mu.TryLock()
	s.Go("drop", func(*schedtest.Actor) { mu.Unlock() })
}

func Loop(s *schedtest.Scenario) {
	var mu sync.Mutex
	mu.Lock()
	s.Go("drop", func(*schedtest.Actor) {
		for range 2 {
			mu.Unlock()
		}
	})
}

func Lanes(s *schedtest.Scenario) {
	var mu sync.Mutex
	mu.Lock()
	slots := make([]int, 2)
	s.Group("worker", 2, func(a *schedtest.Actor) {
		mu.Lock()
		slots[a.Index()]++
		mu.Unlock()
	})
	s.Go("release", func(*schedtest.Actor) { mu.Unlock() })
	s.Lanes(0, slots)
}
