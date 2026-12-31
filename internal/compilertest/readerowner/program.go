package readerowner

import (
	"sync"
	"sync/atomic"

	st "github.com/loov/schedtest"
)

// The package's lock order makes the model track holders, including
// on unrelated locks.

//schedtest:lockorder entry.mu by id

type entry struct {
	mu sync.Mutex
	id int
}

// Grouped can have two named readers and the anonymous setup reader
// at once. If the first release drops a named reader, that actor can
// choose which of the remaining readers to drop when it releases.
func Grouped(s *st.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	s.Go("release", func(*st.Actor) { mu.RUnlock() })
	s.Group("reader", 2, func(a *st.Actor) {
		mu.RLock()
		a.Step("held")
		mu.RUnlock()
	})
}

type lock = sync.RWMutex

func hold[T ~int](mu *lock, a *st.Actor, n T) {
	mu.RLock()
	defer mu.RUnlock()
	mu.RLock()
	defer mu.RUnlock()
	a.Choose("held", int(n))
}

// The two read locks taken by one actor give the releaser only one
// choice of named reader. A deferred release can change the choices
// while another actor is parked at RUnlock.
func Nested(s *st.Scenario) {
	var state struct{ mu lock }
	state.mu.RLock()
	s.Go("reader", func(a *st.Actor) { hold(&state.mu, a, 2) })
	s.Go("release", func(*st.Actor) { defer state.mu.RUnlock() })
}

// A failed try is an observable action. The pre-release gap and the
// choice of reader can put the same actor at two consecutive RUnlock
// offers with different numbers of variants.
func Gap(s *st.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	s.Go("release", func(*st.Actor) {
		mu.TryLock()
		mu.RUnlock()
	})
	s.Go("reader", func(a *st.Actor) {
		if mu.TryRLock() {
			defer mu.RUnlock()
			a.Step("held")
		}
	})
}

// When a reader exits holding a read lock, its lock and the setup lock
// contribute a single anonymous choice, even for an already parked release.
func Stranded(s *st.Scenario) {
	var mu sync.RWMutex
	mu.RLock()
	s.Group("reader", 2, func(a *st.Actor) {
		mu.RLock()
		a.Step("held")
	})
	s.Go("release", func(*st.Actor) { mu.RUnlock() })
}

// After Store the actor can pause before releasing the setup lock.
// Releasing its own lock after Load does not need that pause.
func Store(s *st.Scenario) {
	var mu sync.Mutex
	var ready atomic.Bool
	mu.Lock()
	s.Go("release", func(*st.Actor) {
		ready.Store(true)
		mu.Unlock()
	})
	s.Go("take", func(*st.Actor) {
		mu.Lock()
		if !ready.Load() {
			panic("missing store")
		}
		mu.Unlock()
	})
}

// A terminal call can leave a branch and its successors unreachable.
func AfterFatal(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("actor", func(a *st.Actor) {
		mu.Lock()
		mu.Unlock()
		a.Fatal("stop")
		if a.Step("x") {
			if a.Step("y") {
				a.Step("z")
			}
		}
	})
}

func Disabled(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("actor", func(a *st.Actor) {
		mu.Lock()
		if false {
			if a.Step("x") {
				mu.Unlock()
			}
		}
		mu.Unlock()
	})
}
