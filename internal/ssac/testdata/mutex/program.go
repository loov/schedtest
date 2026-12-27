package mutex

import (
	"sync"

	st "github.com/loov/schedtest"
)

// Counter pauses in the critical section. A second actor can enter,
// but cannot read the old count until the first actor unlocks.
func Counter(s *st.Scenario) {
	var mu sync.Mutex
	var count int
	s.Group("inc", 3, func(a *st.Actor) {
		mu.Lock()
		n := count
		a.Step("update")
		count = n + 1
		mu.Unlock()
	})
	s.Invariant(func() bool { return count <= 3 })
}

// Reset carries a value through lock acquisition and branches on
// it before a common unlock, as in internal/modeltest.TestEntry.
func Reset(s *st.Scenario) {
	var mu sync.Mutex
	var n int
	s.Group("inc", 2, func(a *st.Actor) { mu.Lock(); n++; mu.Unlock() })
	s.Go("check", func(a *st.Actor) {
		want := a.Choose("count", 3)
		mu.Lock()
		if want == n {
			n = 0
		}
		mu.Unlock()
	})
}

func Cycle(s *st.Scenario) {
	var x, y sync.Mutex
	s.Go("forward", func(a *st.Actor) { x.Lock(); y.Lock(); y.Unlock(); x.Unlock() })
	s.Go("reverse", func(a *st.Actor) { y.Lock(); x.Lock(); x.Unlock(); y.Unlock() })
}

func Conditional(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("conditional", func(a *st.Actor) {
		if a.Choose("take", 2) > 0 {
			mu.Lock()
		}
		mu.Unlock()
	})
}
func Foreign(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("one", func(a *st.Actor) { mu.Lock() })
	s.Go("two", func(a *st.Actor) { mu.Unlock() })
}
func Double(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("double", func(a *st.Actor) { mu.Lock(); mu.Unlock(); mu.Unlock() })
}
func Try(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("try", func(a *st.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

type fake struct{}

func (*fake) Lock()   {}
func (*fake) Unlock() {}
func Lookalike(s *st.Scenario) {
	var mu fake
	s.Go("fake", func(a *st.Actor) { mu.Lock(); mu.Unlock() })
}
