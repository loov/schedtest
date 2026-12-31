package structcase

import "github.com/loov/schedtest"

// Each return writes a different field. The first result must survive
// the second call even when another actor has overwritten the first field.
func StackCallers(s *schedtest.Scenario) {
	var x, y int
	s.Go("caller", func(a *schedtest.Actor) {
		first := sumDepth(a, 2)
		x = 100 + first
		second := sumDepth(a, 3)
		y = 10*first + second
		a.Step("done")
	})
	s.Go("left", func(*schedtest.Actor) { x = -1 })
	s.Go("right", func(*schedtest.Actor) { y = -1 })
	s.Invariant(func() bool {
		return (x == 0 || x == 103 || x == -1) && (y == 0 || y == 36 || y == -1)
	})
}

// A zero-depth call returns directly from the leaf. The two orderings
// also vary which expansion supplies the shared recursive body.
func StackZeroFirst(s *schedtest.Scenario) {
	var x, y int
	s.Go("caller", func(a *schedtest.Actor) {
		first := sumDepth(a, 0)
		x = 100 + first
		second := sumDepth(a, 2)
		y = 10*first + second
		a.Step("done")
	})
	s.Invariant(func() bool { return (x == 0 || x == 100) && (y == 0 || y == 3) })
}

func StackZeroSecond(s *schedtest.Scenario) {
	var x, y int
	s.Go("caller", func(a *schedtest.Actor) {
		first := sumDepth(a, 2)
		x = 100 + first
		second := sumDepth(a, 0)
		y = 10*first + second
		a.Step("done")
	})
	s.Invariant(func() bool { return (x == 0 || x == 103) && (y == 0 || y == 30) })
}

// The first result can be the sole owner of its backing while the
// second call works on fixed arrays and another writer publishes.
func StackPointerCallers(s *schedtest.Scenario) {
	var fixed, other, tail [2]int
	data := []int{1, 7}
	s.Group("writer", 2, func(a *schedtest.Actor) {
		i := a.Index()
		saved := []int{1, 7 + i}
		data = saved
		first := resultDepth(a, 1, &saved[1], &fixed[i])
		second := resultDepth(a, 2, &other[i], &tail[i])
		*first += 10
		*second += 20
		if *first != 17+i || fixed[i] != 1 || other[i] != 21 || tail[i] != 2 {
			panic("wrong recursive return address")
		}
		a.Step("done")
	})
	s.Invariant(func() bool { return data[0] == 1 })
}

// The first result is the last live reference to local. The second
// call also has a directly live array that did not exist at the first.
func StackPrivateCallers(s *schedtest.Scenario) {
	var fixed [3]int
	s.Go("caller", func(a *schedtest.Actor) {
		var local [2]int
		local[1] = 7
		first := resultDepth(a, 1, &local[1], &fixed[0])
		var saved [2]int
		saved[0] = *first + 1
		second := resultDepth(a, 2, &fixed[1], &fixed[2])
		*first += 10
		*second += 20
		if *first != 17 || saved[0] != 8 || fixed[0] != 1 || fixed[1] != 21 || fixed[2] != 2 {
			panic("lost private caller data")
		}
		a.Step("done")
	})
}

// A dynamic depth needs its actual countdown, even when the longest
// expansion belongs to a different call with a constant depth.
func StackChoice(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		first := sumDepth(a, 3)
		n := a.Choose("depth", 3)
		second := sumDepth(a, n)
		last := sumDepth(a, 0)
		if first != 6 || last != 0 || second != n*(n+1)/2 {
			panic("wrong depth")
		}
		a.Step("done")
	})
}

// No actor register keeps the choice alive. The suspended levels
// must carry the countdown through each add, including the first call.
func StackConsumedChoice(s *schedtest.Scenario) {
	var x int
	s.Go("caller", func(a *schedtest.Actor) {
		x = sumDepth(a, 3) + sumDepth(a, a.Choose("depth", 3))
		a.Step("done")
	})
	s.Invariant(func() bool { return x == 0 || x == 6 || x == 7 || x == 9 })
}
