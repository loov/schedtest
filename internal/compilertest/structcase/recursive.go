package structcase

import "github.com/loov/schedtest"

func descend(a *schedtest.Actor, depth int) (int, int) {
	if depth == 0 {
		a.Step("leaf")
		return 0, 1
	}
	local := a.Choose("bit", 2)
	sum, n := descend(a, depth-1)
	a.Step("back")
	return sum + local, n + 1
}

func Recursion(s *schedtest.Scenario) {
	s.Go("rec", func(a *schedtest.Actor) {
		depth := a.Choose("depth", 4)
		sum, n := descend(a, depth)
		if n != depth+1 || sum < 0 || sum > depth {
			a.Fatal("wrong stack")
		}
		if sum == 2 {
			a.Step("two")
		}
	})
}

func twiceRec(a *schedtest.Actor, n int) int {
	if n == 0 {
		a.Step("leaf")
		return 1
	}
	return twiceRec(a, n-1) + twiceRec(a, n-1)
}

func Trees(s *schedtest.Scenario) {
	s.Go("tree", func(a *schedtest.Actor) {
		if twiceRec(a, 2) != 4 {
			a.Fatal("wrong tree")
		}
	})
}

func BadDepth(s *schedtest.Scenario) {
	s.Go("negative", func(a *schedtest.Actor) { descend(a, -1) })
}

func TooDeep(s *schedtest.Scenario) {
	s.Go("deep", func(a *schedtest.Actor) { descend(a, 1000) })
}

func indirect(a *schedtest.Actor, n int) int {
	if n == 0 {
		return 1
	}
	return back(a, n-1)
}
func back(a *schedtest.Actor, n int) int { return indirect(a, n) }

func Mutual(s *schedtest.Scenario) {
	s.Go("mutual", func(a *schedtest.Actor) { indirect(a, 3) })
}

func wrong(a *schedtest.Actor, n int) int {
	if n == 0 {
		return 0
	}
	return wrong(a, n+1)
}

func Increasing(s *schedtest.Scenario) {
	s.Go("increasing", func(a *schedtest.Actor) { wrong(a, 1) })
}

// The first actor call has no recursive children. The second visits
// 64 leaves while retaining at most six pending self calls.
func DeepTree(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		first := twiceRec(a, 0)
		second := twiceRec(a, 6)
		if first != 1 || second != 64 {
			a.Fatal("wrong tree returns")
		}
	})
}

func SkipZeroSibling(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) { skipZero(a, 1) })
}

func skipZero(a *schedtest.Actor, n int) int {
	if n == 0 {
		a.Step("leaf")
		return 1
	}
	left := skipZero(a, n-1)
//line skip.go:17
	return left + skipZero(a, n-2)
}

func NondecreasingSibling(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) { stuckRight(a, 1) })
}

func stuckRight(a *schedtest.Actor, n int) int {
	if n == 0 {
		a.Step("leaf")
		return 1
	}
	left := stuckRight(a, n-1)
//line sibling.go:42
	return left + stuckRight(a, n)
}

func countLeaves(depth int) int {
	if depth == 0 {
		return 1
	}
	return countLeaves(depth-1) + countLeaves(depth-1)
}

// The stack fits in 21 frames but the tree exceeds one step's budget.
func TreeBudget(s *schedtest.Scenario) {
	s.Go("count", func(*schedtest.Actor) {
		if countLeaves(20) != 1<<20 {
			panic("wrong count")
		}
	})
}
