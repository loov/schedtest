package waitgroup

import (
	"sync"
	"sync/atomic"

	"github.com/loov/schedtest"
)

func finish[T any](wg *sync.WaitGroup, p *T, v T) {
	defer wg.Done()
	*p = v
}

func Join(s *schedtest.Scenario) {
	var r struct {
		wg   sync.WaitGroup
		x, y int
	}
	r.wg.Add(1)
	r.wg.Add(1)
	s.Go("left", func(*schedtest.Actor) { finish(&r.wg, &r.x, 3) })
	s.Go("right", func(*schedtest.Actor) { r.y = 4; r.wg.Done() })
	s.Group("read", 2, func(*schedtest.Actor) {
		wait := func() { r.wg.Wait() }
		wait()
		if r.x+r.y != 7 {
			panic("early wait")
		}
	})
}

func Order(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	var v atomic.Int32
	got := int32(-1)
	wg.Add(1)
	s.Go("write", func(*schedtest.Actor) {
		defer wg.Done()
		defer v.Store(1)
	})
	s.Go("read", func(*schedtest.Actor) {
		wg.Wait()
		got = v.Load()
	})
	s.Invariant(func() bool { return got == -1 || got == 1 })
}

func Zero(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	s.Go("wait", func(*schedtest.Actor) { wg.Wait(); wg.Wait() })
}

func Blocked(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1)
	s.Go("wait", func(*schedtest.Actor) { wg.Wait() })
}

// Two groups block at different counts. The zero counter is ready.
func BlockedGroups(s *schedtest.Scenario) {
	var zero, a, b sync.WaitGroup
	a.Add(2)
	b.Add(3)
	s.Go("done", func(*schedtest.Actor) { defer b.Done() })
	s.Group("a", 2, func(*schedtest.Actor) {
		zero.Wait()
		func() { a.Wait() }()
	})
	s.Go("b", func(*schedtest.Actor) { b.Done(); b.Wait() })
}

func Extra(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1)
	s.Group("done", 2, func(*schedtest.Actor) { defer wg.Done() })
}

func Duplicate(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1)
	s.Go("done", func(*schedtest.Actor) { defer wg.Done(); wg.Done() })
}

func Underflow(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	wg.Add(-1)
	s.Go("wait", func(*schedtest.Actor) { wg.Wait() })
}

func Overflow(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1<<31 - 1)
	wg.Add(1)
	s.Go("wait", func(*schedtest.Actor) { wg.Wait() })
}

func Add(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	s.Go("add", func(*schedtest.Actor) { wg.Add(1) })
}

func Indirect(s *schedtest.Scenario) {
	var wg [2]sync.WaitGroup
	s.Group("done", 2, func(a *schedtest.Actor) { wg[a.Index()].Done() })
}

func Repeated(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1)
	s.Go("done", func(*schedtest.Actor) {
		for range 2 {
			wg.Done()
		}
	})
}

func DeferredWait(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	s.Go("wait", func(*schedtest.Actor) { defer wg.Wait() })
}

func retry(n *atomic.Int32) {
	for {
		v := n.Load()
		if n.CompareAndSwap(v, v+1) {
			return
		}
	}
}

func Retry(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	var n atomic.Int32
	wg.Add(2)
	s.Group("work", 2, func(*schedtest.Actor) {
		defer wg.Done()
		retry(&n)
	})
	s.Go("join", func(*schedtest.Actor) {
		wg.Wait()
		if n.Load() != 2 {
			panic("lost update")
		}
	})
}

func LoopDefer(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	var n atomic.Int32
	wg.Add(1)
	s.Go("work", func(*schedtest.Actor) {
		for {
			defer wg.Done()
			v := n.Load()
			if n.CompareAndSwap(v, v+1) {
				return
			}
		}
	})
}

func NoProgress(s *schedtest.Scenario) {
	var n atomic.Int32
	s.Go("work", func(*schedtest.Actor) {
		for {
			v := n.Load()
			n.Store(v + 1)
			if n.CompareAndSwap(v, v+2) {
				return
			}
		}
	})
}

func Spin(s *schedtest.Scenario) {
	var n atomic.Int32
	var skip bool
	s.Go("work", func(*schedtest.Actor) {
		for {
			if skip {
				continue
			}
			v := n.Load()
			if n.CompareAndSwap(v, v+1) {
				return
			}
		}
	})
}

// A positive delta after Wait must offer a scheduling point. The
// matching subtraction can run in the same step as the addition.
func Rearm(s *schedtest.Scenario) {
	var wg sync.WaitGroup
	s.Go("reset", func(a *schedtest.Actor) {
		delta := a.Choose("count", 2)
		wg.Wait()
		wg.Add(delta)
		wg.Add(-delta)
		wg.Wait()
	})
}
