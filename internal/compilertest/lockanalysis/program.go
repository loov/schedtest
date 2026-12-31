package lockanalysis

import (
	"sync"

	"github.com/loov/schedtest"
)

// Model analysis visits the whole setup, even when specialization
// skips an actor registration. A probe on a different lock still
// makes the holder's release observable.
func Plain(s *schedtest.Scenario) {
	var mu, probe sync.Mutex
	s.Go("holder", func(*schedtest.Actor) { mu.Lock(); mu.Unlock() })
	for i := range 1 {
		if i != 0 {
			s.Go("skipped", func(*schedtest.Actor) { probe.TryLock() })
		}
	}
}

type gate = sync.RWMutex

func probe[T ~int](mu *gate, _ T) { mu.TryLock() }

func Writer(s *schedtest.Scenario) {
	var mu gate
	for i := range 1 {
		if i != 0 {
			s.Go("skipped", func(*schedtest.Actor) { probe(&mu, 1) })
		}
	}
	s.Go("holder", func(*schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
	})
}

// A read probe exposes the release but leaves the internal writer
// mutex invisible.
func Reader(s *schedtest.Scenario) {
	var mu sync.RWMutex
	for i := range 1 {
		if i != 0 {
			mu.TryRLock()
		}
	}
	s.Go("holder", func(*schedtest.Actor) { mu.Lock(); mu.Unlock() })
}

func NoProbe(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("holder", func(*schedtest.Actor) { mu.Lock(); mu.Unlock() })
}

// Ignoring an attempt's result still takes the lock on success.
func Ignored(s *schedtest.Scenario) {
	var mu sync.Mutex
	var rw sync.RWMutex
	s.Go("probe", func(*schedtest.Actor) {
		mu.TryLock()
		rw.TryLock()
		rw.TryRLock()
	})
}

// A successful read attempt must acquire the lock even without a use
// of the returned boolean. Otherwise RUnlock reports an unlocked lock.
func IgnoredRead(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("reader", func(*schedtest.Actor) {
		mu.TryRLock()
		mu.RUnlock()
	})
}
