package setupcallback

import (
	"encoding/hex"

	"github.com/loov/schedtest"
)

type callback = func(int) int

func double(n int) int { return 2 * n }

func inc[T ~int](n T) T { return n + 1 }

func register(s *schedtest.Scenario, f callback) {
	alias := f
	s.Go("worker", func(a *schedtest.Actor) {
		a.Choose("pick", alias(2))
	})
}

// Only the function value distinguishes the two registrations.
func Distinct(s *schedtest.Scenario) {
	register(s, double)
	register(s, func(n int) int { return n + 1 })
}

func relay[T ~int](s *schedtest.Scenario, f callback, _ T) {
	register(s, f)
}

func Loop(s *schedtest.Scenario) {
	for i := range 2 {
		relay(s, inc[int], i)
	}
}

func schedule(s *schedtest.Scenario, f func(*schedtest.Actor, int) int) {
	s.Go("worker", func(a *schedtest.Actor) {
		n := a.Choose("count", 2)
		if f(a, n) != n+1 {
			panic("lost count")
		}
	})
}

func Pause(s *schedtest.Scenario) {
	schedule(s, func(a *schedtest.Actor, n int) int {
		a.Step("pause")
		return n + 1
	})
}

func reassign(s *schedtest.Scenario, f callback) {
	s.Go("worker", func(a *schedtest.Actor) { a.Choose("pick", f(2)) })
	f = double
}

func Mutable(s *schedtest.Scenario) { reassign(s, inc[int]) }

func mutate(s *schedtest.Scenario, f callback) {
	s.Go("worker", func(a *schedtest.Actor) {
		f = double
		a.Choose("pick", f(2))
	})
}

func ActorStore(s *schedtest.Scenario) { mutate(s, inc[int]) }

func replace(p *callback) { *p = double }

func escape(s *schedtest.Scenario, f callback) {
	s.Go("worker", func(a *schedtest.Actor) { a.Choose("pick", f(2)) })
	replace(&f)
}

func Escaped(s *schedtest.Scenario) { escape(s, inc[int]) }

func Captured(s *schedtest.Scenario) {
	width := 1
	register(s, func(n int) int { return n + width })
	width++
}

var current = double

func Dynamic(s *schedtest.Scenario) { register(s, current) }

func Nil(s *schedtest.Scenario) { register(s, nil) }

func Foreign(s *schedtest.Scenario) { register(s, hex.EncodedLen) }

func CapturedLoop(s *schedtest.Scenario) {
	for i := range 2 {
		width := i
		relay(s, func(n int) int { return n + width }, i)
	}
}

func UnknownCapture(s *schedtest.Scenario) {
	width := []int{1}
	register(s, func(n int) int { return n + width[0] })
}

func poll(ch chan int) int {
	select {
	case <-ch:
		return 0
	default:
		return 1
	}
}

// Both polls inline the same select, each with a different capture.
func PollTwice(s *schedtest.Scenario) {
	left, right := make(chan int), make(chan int)
	register(s, func(n int) int { return n + poll(left) + poll(right) })
}

func Blocking(s *schedtest.Scenario) {
	left, right := make(chan int), make(chan int)
	register(s, func(n int) int {
		select {
		case <-left:
			return n
		case <-right:
			return n + 1
		}
	})
}

// Both calls park in the same helper. Only the second channel has a
// value, so using the actor's first binding for both changes the result.
func PollReady(s *schedtest.Scenario) {
	empty, ready := make(chan int), make(chan int, 1)
	ready <- 3
	register(s, func(n int) int {
		first := poll(empty)
		second := poll(ready)
		if first != 1 || second != 0 {
			panic("wrong channel")
		}
		return n
	})
}
