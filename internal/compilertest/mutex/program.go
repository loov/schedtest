package mutex

import (
	"sync"

	"github.com/loov/schedtest"
)

// Counter pauses in the critical section. A second actor can enter,
// but cannot read the old count until the first actor unlocks.
func Counter(s *schedtest.Scenario) {
	var mu sync.Mutex
	var count int
	s.Group("inc", 3, func(a *schedtest.Actor) {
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
func Reset(s *schedtest.Scenario) {
	var mu sync.Mutex
	var n int
	s.Group("inc", 2, func(a *schedtest.Actor) { mu.Lock(); n++; mu.Unlock() })
	s.Go("check", func(a *schedtest.Actor) {
		want := a.Choose("count", 3)
		mu.Lock()
		if want == n {
			n = 0
		}
		mu.Unlock()
	})
}

func Cycle(s *schedtest.Scenario) {
	var x, y sync.Mutex
	s.Go("forward", func(a *schedtest.Actor) { x.Lock(); y.Lock(); y.Unlock(); x.Unlock() })
	s.Go("reverse", func(a *schedtest.Actor) { y.Lock(); x.Lock(); x.Unlock(); y.Unlock() })
}

func Conditional(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("conditional", func(a *schedtest.Actor) {
		if a.Choose("take", 2) > 0 {
			mu.Lock()
		}
		mu.Unlock()
	})
}
func Foreign(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("one", func(a *schedtest.Actor) { mu.Lock() })
	s.Go("two", func(a *schedtest.Actor) { mu.Unlock() })
}
func Double(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("double", func(a *schedtest.Actor) { mu.Lock(); mu.Unlock(); mu.Unlock() })
}
func Try(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("try", func(a *schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		}
	})
}

type fake struct{}

func (*fake) Lock()   {}
func (*fake) Unlock() {}
func Lookalike(s *schedtest.Scenario) {
	var mu fake
	s.Go("fake", func(a *schedtest.Actor) { mu.Lock(); mu.Unlock() })
}

type alias = sync.Mutex

// Deferred holds both locks over a suspension and releases them on
// either return path, including the early one.
func Deferred(s *schedtest.Scenario) {
	var x, y alias
	var count int
	s.Group("work", 2, func(a *schedtest.Actor) {
		x.Lock()
		defer x.Unlock()
		y.Lock()
		defer y.Unlock()
		if a.Choose("skip", 2) == 1 {
			return
		}
		count++
	})
	s.Invariant(func() bool { return count <= 2 })
}
func Split(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("actor", func(a *schedtest.Actor) {
		mu.Lock()
		if a.Choose("defer", 2) == 1 {
			defer mu.Unlock()
		}
		a.Step("join")
	})
}
func TwiceDeferred(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("actor", func(a *schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		mu.Unlock()
	})
}
func OtherDefer(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("actor", func(a *schedtest.Actor) {
		mu.Lock()
		defer func() { mu.Unlock() }()
	})
}

// Slots uses global actor indices, including the preceding registration.
// The index crosses a lock gate and is read again inside an assertion.
func Slots(s *schedtest.Scenario) {
	var mu sync.Mutex
	var visited [3]bool
	s.Go("first", func(a *schedtest.Actor) {
		if a.Index() != 0 {
			a.Fatal("wrong leader")
		}
	})
	s.Group("slot", 2, func(a *schedtest.Actor) {
		i := a.Index()
		mu.Lock()
		defer mu.Unlock()
		if i == 0 || visited[i] {
			a.Fatalf("repeated slot %d", a.Index())
		}
		visited[i] = true
	})
	s.Invariant(func() bool { return !visited[0] })
}

// Recovery runs before the deferred lock. The helper has to preserve
// the result until the actor acquires the lock and returns.
func acquireAfterRecover(mu *sync.Mutex, fault bool) (failed bool) {
	defer mu.Lock()
	defer func() { failed = recover() != nil }()
	if fault {
		panic("fault")
	}
	return true
}

func DeferredAcquire(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("caller", func(a *schedtest.Actor) {
		fault := a.Choose("fault", 2) != 0
		if acquireAfterRecover(&mu, fault) != fault {
			panic("lost result")
		}
		mu.Unlock()
	})
}

// TryDeferred lets the contender distinguish returning with the mutex
// still held from completing the deferred release.
func TryDeferred(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("owner", func(*schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
	})
	s.Go("contender", func(a *schedtest.Actor) {
		if mu.TryLock() {
			mu.Unlock()
		} else {
			a.Step("busy")
		}
	})
}

type total struct {
	mu sync.Mutex
	n  int
}
