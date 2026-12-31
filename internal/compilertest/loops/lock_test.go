package loops

import (
	"sync"

	"github.com/loov/schedtest"
)

type lockAlias = sync.Mutex

func add[T ~int](mu *lockAlias, n *T) {
	mu.Lock()
	*n++
	mu.Unlock()
}

func paired(s *schedtest.Scenario) {
	var mu lockAlias
	n := 0
	s.Group("count", 2, func(*schedtest.Actor) {
		for range 2 {
			add(&mu, &n)
		}
	})
	s.Invariant(func() bool { return n <= 4 })
}

func loopUnmatched(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("bad", func(*schedtest.Actor) {
		for range 2 {
			mu.Lock()
		}
	})
}

func loopInitial(s *schedtest.Scenario) {
	var mu sync.Mutex
	mu.Lock()
	s.Go("bad", func(*schedtest.Actor) {
		for range 2 {
			mu.Unlock()
			mu.Lock()
		}
	})
}

func loopWrong(s *schedtest.Scenario) {
	var mu, other sync.Mutex
	s.Go("bad", func(*schedtest.Actor) {
		for range 2 {
			mu.Lock()
			other.Unlock()
		}
	})
}

func loopPartial(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("bad", func(a *schedtest.Actor) {
		for range 2 {
			mu.Lock()
			if a.Step("again") {
				mu.Unlock()
			}
		}
	})
}

func loopDeferred(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("bad", func(*schedtest.Actor) {
		for range 2 {
			mu.Lock()
			defer mu.Unlock()
		}
	})
}

func loopRead(s *schedtest.Scenario) {
	var mu sync.RWMutex
	s.Go("bad", func(*schedtest.Actor) {
		for range 2 {
			mu.RLock()
			mu.RUnlock()
		}
	})
}

func release(mu *lockAlias) { mu.Unlock() }

func loopBranch(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("both", func(a *schedtest.Actor) {
		for range 2 {
			mu.Lock()
			if a.Choose("path", 2) == 0 {
				mu.Unlock()
			} else {
				release(&mu)
			}
		}
	})
}

func loopPartialHelper(s *schedtest.Scenario) {
	var mu lockAlias
	lock := &mu
	s.Go("one", func(a *schedtest.Actor) {
		for range 2 {
			lock.Lock()
			if a.Choose("path", 2) == 0 {
				release(lock)
			}
		}
	})
}
