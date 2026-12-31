package structcase

import "github.com/loov/schedtest"

func mixedExit(a *schedtest.Actor, n int) int {
	if n == 0 {
		a.Step("leaf")
		return 1
	}
	if n == 2 {
		return 20
	}
	a.Step("branch")
	return n + mixedExit(a, n-1)
}

// The first branch must reach the leaf before the actor stores x.
// The last branch of the second call returns through a silent child
// and stores y in the same step.
func MixedExitDepths(s *schedtest.Scenario) {
	var x, y int
	s.Go("caller", func(a *schedtest.Actor) {
		x = mixedExit(a, 1)
		a.Step("between")
		y = mixedExit(a, 4)
	})
	s.Go("left", func(*schedtest.Actor) { x = -1 })
	s.Go("right", func(*schedtest.Actor) { y = -1 })
	s.Invariant(func() bool {
		return (x == 0 || x == 2 || x == -1) && (y == 0 || y == 27 || y == -1)
	})
}

func chooseExit(a *schedtest.Actor, n int) int {
	if n == 0 {
		if a.Choose("base", 2) == 0 {
			a.Step("low")
			return 2
		}
		a.Step("high")
		return 3
	}
	if a.Choose("stop", 2) == 1 {
		return 10 * n
	}
	return n + chooseExit(a, n-1)
}

// A stop choice can return straight to the store. A base choice
// always suspends again before either return.
func ChosenExit(s *schedtest.Scenario) {
	var x int
	s.Go("caller", func(a *schedtest.Actor) { x = chooseExit(a, 3) })
	s.Go("writer", func(*schedtest.Actor) { x = -1 })
	s.Invariant(func() bool {
		return x == 0 || x == -1 || x == 30 || x == 23 || x == 15 || x == 8 || x == 9
	})
}
