package structcase

import "github.com/loov/schedtest"

// Both invocations can suspend with the same argument. The first
// return writes x. The second needs the first result and writes y.
func SharedReturns(s *schedtest.Scenario) {
	var x, y int
	s.Go("caller", func(a *schedtest.Actor) {
		n := a.Choose("input", 2)
		first := pick(a, n)
		x = first
		second := pick(a, 1)
		y = first + second
		a.Step("done")
	})
	s.Invariant(func() bool {
		return 0 <= x && x <= 3 && (y == 0 || y-x == 1 || y-x == 3)
	})
}

// A recursive edge assigns the next parameter registers in parallel.
// Returning reads each frame's own first argument.
func swapDepth(a *schedtest.Actor, depth, x, y int) int {
	if depth == 0 {
		a.Step("leaf")
		return x
	}
	n := swapDepth(a, depth-1, y, x)
	a.Step("unwind")
	return 10*n + x
}

func SwapDepths(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		if swapDepth(a, 3, 1, 2) != 2121 {
			panic("wrong arguments")
		}
	})
}

// The final expansion moves the prefix before its depth guard into
// the parent block. Sharing that block would execute this step twice.
func beforeGuard(a *schedtest.Actor, n int) int {
	a.Step("before")
	if n == 0 {
		return 1
	}
	return 1 + beforeGuard(a, n-1)
}

func GuardPrefix(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		if beforeGuard(a, 1) != 2 {
			panic("wrong count")
		}
	})
}

func sumDepth(a *schedtest.Actor, n int) int {
	if n == 0 {
		a.Step("leaf")
		return 0
	}
	sum := sumDepth(a, n-1)
	a.Step("add")
	return sum + n
}

func DeepSum(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		if sumDepth(a, 16) != 136 {
			panic("lost a frame")
		}
	})
}

// The last add returns directly into a shared store. Its PC is the
// same as the earlier add, which only modifies private registers.
func StackWrite(s *schedtest.Scenario) {
	var x int
	s.Go("caller", func(a *schedtest.Actor) { x = sumDepth(a, 2) })
	s.Go("writer", func(*schedtest.Actor) { x = -1 })
	s.Invariant(func() bool { return x == 0 || x == -1 || x == 3 })
}
