package agreement

import "github.com/loov/schedtest"

// Compute interleaves two arithmetic updates and exposes each branch as a
// labeled step.
//
//schedtest:scenario
func Compute(s *schedtest.Scenario) {
	var x int
	s.Go("left", func(a *schedtest.Actor) {
		a.Step("read")
		n := x + 1
		a.Step("write")
		x = n + 3
		if x&1 != 0 {
			a.Step("odd")
		} else {
			a.Step("even")
		}
	})
	s.Go("right", func(a *schedtest.Actor) {
		a.Step("read")
		n := x + 2
		a.Step("write")
		x = n - 4
		if x&2 != 0 {
			a.Step("high")
		} else {
			a.Step("low")
		}
	})
}

// Lost splits counter updates so the invariant can detect a write that
// overwrites another.
//
//schedtest:scenario
func Lost(s *schedtest.Scenario) {
	var n, writes int
	s.Group("writer", 2, func(a *schedtest.Actor) {
		a.Step("read")
		old := n
		a.Step("write")
		n = old + 1
		writes++
	})
	s.Invariant(func() bool { return n == writes })
}

// Stuck blocks a reader on a channel with no sender.
//
//schedtest:scenario
func Stuck(s *schedtest.Scenario) {
	data := make(chan int, 1)
	s.Go("reader", func(a *schedtest.Actor) {
		a.Step("read")
		<-data
	})
}
