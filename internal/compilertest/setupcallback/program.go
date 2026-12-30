package setupcallback

import (
	"encoding/hex"

	st "github.com/loov/schedtest"
)

type callback = func(int) int

func double(n int) int { return 2 * n }

func inc[T ~int](n T) T { return n + 1 }

func register(s *st.Scenario, f callback) {
	alias := f
	s.Go("worker", func(a *st.Actor) {
		a.Choose("pick", alias(2))
	})
}

// Only the function value distinguishes the two registrations.
func Distinct(s *st.Scenario) {
	register(s, double)
	register(s, func(n int) int { return n + 1 })
}

func relay[T ~int](s *st.Scenario, f callback, _ T) {
	register(s, f)
}

func Loop(s *st.Scenario) {
	for i := range 2 {
		relay(s, inc[int], i)
	}
}

func schedule(s *st.Scenario, f func(*st.Actor, int) int) {
	s.Go("worker", func(a *st.Actor) {
		n := a.Choose("count", 2)
		if f(a, n) != n+1 {
			panic("lost count")
		}
	})
}

func Pause(s *st.Scenario) {
	schedule(s, func(a *st.Actor, n int) int {
		a.Step("pause")
		return n + 1
	})
}

func reassign(s *st.Scenario, f callback) {
	s.Go("worker", func(a *st.Actor) { a.Choose("pick", f(2)) })
	f = double
}

func Mutable(s *st.Scenario) { reassign(s, inc[int]) }

func mutate(s *st.Scenario, f callback) {
	s.Go("worker", func(a *st.Actor) {
		f = double
		a.Choose("pick", f(2))
	})
}

func ActorStore(s *st.Scenario) { mutate(s, inc[int]) }

func replace(p *callback) { *p = double }

func escape(s *st.Scenario, f callback) {
	s.Go("worker", func(a *st.Actor) { a.Choose("pick", f(2)) })
	replace(&f)
}

func Escaped(s *st.Scenario) { escape(s, inc[int]) }

func Captured(s *st.Scenario) {
	width := 1
	register(s, func(n int) int { return n + width })
	width++
}

var current = double

func Dynamic(s *st.Scenario) { register(s, current) }

func Nil(s *st.Scenario) { register(s, nil) }

func Foreign(s *st.Scenario) { register(s, hex.EncodedLen) }

func CapturedLoop(s *st.Scenario) {
	for i := range 2 {
		width := i
		relay(s, func(n int) int { return n + width }, i)
	}
}

func UnknownCapture(s *st.Scenario) {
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
func PollTwice(s *st.Scenario) {
	left, right := make(chan int), make(chan int)
	register(s, func(n int) int { return n + poll(left) + poll(right) })
}

func Blocking(s *st.Scenario) {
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
func PollReady(s *st.Scenario) {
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
