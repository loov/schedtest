package waitgroup

import (
	"sync"
	"sync/atomic"

	st "github.com/loov/schedtest"
)

type counter = sync.WaitGroup

func finish[T any](wg *counter, p *T, v T) {
	defer wg.Done()
	*p = v
}

func Join(s *st.Scenario) {
	var r struct {
		wg   counter
		x, y int
	}
	r.wg.Add(1)
	r.wg.Add(1)
	s.Go("left", func(*st.Actor) { finish(&r.wg, &r.x, 3) })
	s.Go("right", func(*st.Actor) { r.y = 4; r.wg.Done() })
	s.Group("read", 2, func(*st.Actor) {
		wait := func() { r.wg.Wait() }
		wait()
		if r.x+r.y != 7 {
			panic("early wait")
		}
	})
}

func Order(s *st.Scenario) {
	var wg sync.WaitGroup
	var v atomic.Int32
	got := int32(-1)
	wg.Add(1)
	s.Go("write", func(*st.Actor) {
		defer wg.Done()
		defer v.Store(1)
	})
	s.Go("read", func(*st.Actor) {
		wg.Wait()
		got = v.Load()
	})
	s.Invariant(func() bool { return got == -1 || got == 1 })
}

func Zero(s *st.Scenario) {
	var wg counter
	s.Go("wait", func(*st.Actor) { wg.Wait(); wg.Wait() })
}

func Blocked(s *st.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1)
	s.Go("wait", func(*st.Actor) { wg.Wait() })
}

// Two groups block at different counts. The zero counter is ready.
func BlockedGroups(s *st.Scenario) {
	var zero, a, b counter
	a.Add(2)
	b.Add(3)
	s.Go("done", func(*st.Actor) { defer b.Done() })
	s.Group("a", 2, func(*st.Actor) {
		zero.Wait()
		func() { a.Wait() }()
	})
	s.Go("b", func(*st.Actor) { b.Done(); b.Wait() })
}

func Extra(s *st.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1)
	s.Group("done", 2, func(*st.Actor) { defer wg.Done() })
}

func Duplicate(s *st.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1)
	s.Go("done", func(*st.Actor) { defer wg.Done(); wg.Done() })
}

func Underflow(s *st.Scenario) {
	var wg sync.WaitGroup
	wg.Add(-1)
	s.Go("wait", func(*st.Actor) { wg.Wait() })
}

func Overflow(s *st.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1<<31 - 1)
	wg.Add(1)
	s.Go("wait", func(*st.Actor) { wg.Wait() })
}

func Add(s *st.Scenario) {
	var wg sync.WaitGroup
	s.Go("add", func(*st.Actor) { wg.Add(1) })
}

func Indirect(s *st.Scenario) {
	var wg [2]sync.WaitGroup
	s.Group("done", 2, func(a *st.Actor) { wg[a.Index()].Done() })
}

func Repeated(s *st.Scenario) {
	var wg sync.WaitGroup
	wg.Add(1)
	s.Go("done", func(*st.Actor) {
		for range 2 {
			wg.Done()
		}
	})
}

func DeferredWait(s *st.Scenario) {
	var wg sync.WaitGroup
	s.Go("wait", func(*st.Actor) { defer wg.Wait() })
}

func retry(n *atomic.Int32) {
	for {
		v := n.Load()
		if n.CompareAndSwap(v, v+1) {
			return
		}
	}
}

func Retry(s *st.Scenario) {
	var wg counter
	var n atomic.Int32
	wg.Add(2)
	s.Group("work", 2, func(*st.Actor) {
		defer wg.Done()
		retry(&n)
	})
	s.Go("join", func(*st.Actor) {
		wg.Wait()
		if n.Load() != 2 {
			panic("lost update")
		}
	})
}

func LoopDefer(s *st.Scenario) {
	var wg counter
	var n atomic.Int32
	wg.Add(1)
	s.Go("work", func(*st.Actor) {
		for {
			defer wg.Done()
			v := n.Load()
			if n.CompareAndSwap(v, v+1) {
				return
			}
		}
	})
}

func NoProgress(s *st.Scenario) {
	var n atomic.Int32
	s.Go("work", func(*st.Actor) {
		for {
			v := n.Load()
			n.Store(v + 1)
			if n.CompareAndSwap(v, v+2) {
				return
			}
		}
	})
}

func Spin(s *st.Scenario) {
	var n atomic.Int32
	var skip bool
	s.Go("work", func(*st.Actor) {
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
func Rearm(s *st.Scenario) {
	var wg sync.WaitGroup
	s.Go("reset", func(a *st.Actor) {
		delta := a.Choose("count", 2)
		wg.Wait()
		wg.Add(delta)
		wg.Add(-delta)
		wg.Wait()
	})
}
