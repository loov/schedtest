package setuphelper

import (
	"sync"

	"github.com/loov/schedtest"
)

func register[T ~int](s *schedtest.Scenario, p *T, initial T) {
	alias := p
	s.Go("change", func(a *schedtest.Actor) {
		if *alias != initial {
			a.Fatal("wrong capture")
		}
		*alias++
		a.Step("held")
		if *alias != initial+1 {
			a.Fatal("unexpected write")
		}
	})
}

func forward(s *schedtest.Scenario, p *int, n int) {
	register(s, p, n)
}

func Distinct(s *schedtest.Scenario) {
	for i := range 2 {
		cell := i
		forward(s, &cell, i)
	}
}

type state struct{ n int }

func add(s *schedtest.Scenario, p, q *state) {
	s.Go("add", func(a *schedtest.Actor) {
		p.n++
		a.Step("check")
		if q.n == 0 {
			a.Fatal("separated aliases")
		}
	})
	s.Invariant(func() bool { return q.n <= 2 })
}

func Shared(s *schedtest.Scenario) {
	var v state
	add(s, &v, &v)
	add(s, &v, &v)
}

func reassign(s *schedtest.Scenario, p, q *int) {
	s.Go("write", func(*schedtest.Actor) { *p++ })
	p = q
}

func Mutable(s *schedtest.Scenario) {
	var x, y int
	reassign(s, &x, &y)
}

func change(s *schedtest.Scenario, p, q *int) {
	s.Go("write", func(*schedtest.Actor) { p = q })
}

func CapturedStore(s *schedtest.Scenario) {
	var x, y int
	change(s, &x, &y)
}

func recurse(s *schedtest.Scenario) { recurse(s) }

func Recursive(s *schedtest.Scenario) { recurse(s) }

func branch(s *schedtest.Scenario, flag bool) {
	if flag {
		s.Go("maybe", func(*schedtest.Actor) {})
	}
}

func Branch(s *schedtest.Scenario) { branch(s, true) }

func Nil(s *schedtest.Scenario) { register[int](s, nil, 0) }

func watch(s *schedtest.Scenario, probe func() bool) {
	poll := probe
	s.Go("poll", func(a *schedtest.Actor) {
		if poll() {
			a.Step("acquired")
		}
	})
}

func relay[T ~int](s *schedtest.Scenario, poll func() bool, _ T) {
	watch(s, poll)
}

// Each trip binds the same method to a different lock.
func Receivers(s *schedtest.Scenario) {
	for i := range 2 {
		var mu sync.Mutex
		relay(s, mu.TryLock, i)
	}
}

// Two registrations can name the same lock but probe different modes.
func Modes(s *schedtest.Scenario) {
	type gate = sync.RWMutex
	var mu gate
	watch(s, mu.TryRLock)
	watch(s, mu.TryLock)
}

type fake struct{ n int }

func (*fake) TryLock() bool { return true }

func Lookalike(s *schedtest.Scenario) {
	var mu fake
	watch(s, mu.TryLock)
}

func Closure(s *schedtest.Scenario) {
	var mu sync.Mutex
	watch(s, func() bool { return mu.TryLock() })
}

func rebind(s *schedtest.Scenario, p, q func() bool) {
	s.Go("poll", func(a *schedtest.Actor) { p() })
	p = q
}

func Rebound(s *schedtest.Scenario) {
	var x, y sync.Mutex
	rebind(s, x.TryLock, y.TryLock)
}

func mutate(s *schedtest.Scenario, p, q func() bool) {
	s.Go("poll", func(a *schedtest.Actor) { p = q; p() })
}

func ReboundInActor(s *schedtest.Scenario) {
	var x, y sync.Mutex
	mutate(s, x.TryLock, y.TryLock)
}

func NilReceiver(s *schedtest.Scenario) {
	var p *sync.Mutex
	watch(s, p.TryLock)
}

func release(s *schedtest.Scenario, try func() bool, mu *sync.Mutex) {
	s.Go("release", func(*schedtest.Actor) {
		if try() {
			mu.Unlock()
		}
	})
}

func WrongReceiver(s *schedtest.Scenario) {
	var x, y sync.Mutex
	release(s, x.TryLock, &y)
}

func newState[T ~int](n T) *state { return &state{n: int(n)} }

func makeState(n int) *state { return newState(n) }

func Constructors(s *schedtest.Scenario) {
	for range 2 {
		p := makeState(1)
		alias := p
		s.Go("change", func(a *schedtest.Actor) {
			p.n++
			a.Step("held")
			if alias.n != 2 {
				a.Fatal("lost constructor identity")
			}
		})
	}
}

func pass(p *state) *state { return p }

func ReturnedArgument(s *schedtest.Scenario) {
	var v state
	x := pass(&v)
	add(s, x, &v)
	add(s, &v, x)
}

func ReboundResult(s *schedtest.Scenario) {
	p := makeState(1)
	s.Go("use", func(a *schedtest.Actor) { p.n++ })
	p = makeState(2)
}

func ReboundResultInActor(s *schedtest.Scenario) {
	p := makeState(1)
	q := makeState(2)
	s.Go("change", func(a *schedtest.Actor) { p = q; p.n++ })
}

func nilResult() *state { return nil }

func NilResult(s *schedtest.Scenario) {
	p := nilResult()
	s.Go("use", func(a *schedtest.Actor) { p.n++ })
}

// Two registrations share the first cell. The third must see only
// its own update, including from the invariant registered beside it.
func PartialAlias(s *schedtest.Scenario) {
	var x, y int
	record(s, &x, 2)
	record(s, &y, 1)
	record(s, &x, 2)
}

func record(s *schedtest.Scenario, p *int, limit int) {
	s.Go("add", func(*schedtest.Actor) { *p++ })
	s.Invariant(func() bool { return *p <= limit })
}
