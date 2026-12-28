package loops

import (
	"sync"

	st "github.com/loov/schedtest"
)

type lockAlias = sync.Mutex

func add[T ~int](mu *lockAlias, n *T) {
	mu.Lock()
	*n++
	mu.Unlock()
}

func paired(s *st.Scenario) {
	var mu lockAlias
	n := 0
	s.Group("count", 2, func(*st.Actor) {
		for range 2 {
			add(&mu, &n)
		}
	})
	s.Invariant(func() bool { return n <= 4 })
}

func loopUnmatched(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("bad", func(*st.Actor) {
		for range 2 {
			mu.Lock()
		}
	})
}

func loopInitial(s *st.Scenario) {
	var mu sync.Mutex
	mu.Lock()
	s.Go("bad", func(*st.Actor) {
		for range 2 {
			mu.Unlock()
			mu.Lock()
		}
	})
}

func loopWrong(s *st.Scenario) {
	var mu, other sync.Mutex
	s.Go("bad", func(*st.Actor) {
		for range 2 {
			mu.Lock()
			other.Unlock()
		}
	})
}

func loopPartial(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("bad", func(a *st.Actor) {
		for range 2 {
			mu.Lock()
			if a.Step("again") {
				mu.Unlock()
			}
		}
	})
}

func loopDeferred(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("bad", func(*st.Actor) {
		for range 2 {
			mu.Lock()
			defer mu.Unlock()
		}
	})
}

func loopRead(s *st.Scenario) {
	var mu sync.RWMutex
	s.Go("bad", func(*st.Actor) {
		for range 2 {
			mu.RLock()
			mu.RUnlock()
		}
	})
}

func release(mu *lockAlias) { mu.Unlock() }

func loopBranch(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("both", func(a *st.Actor) {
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

func loopPartialHelper(s *st.Scenario) {
	var mu lockAlias
	lock := &mu
	s.Go("one", func(a *st.Actor) {
		for range 2 {
			lock.Lock()
			if a.Choose("path", 2) == 0 {
				release(lock)
			}
		}
	})
}
