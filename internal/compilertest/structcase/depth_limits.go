package structcase

import "github.com/loov/schedtest"

// Every call, including each leaf, must pause exactly once. Moving the
// guard prefix into the parent and sharing its body would repeat it.
func guardedTree(a *schedtest.Actor, n int) int {
	a.Step("before")
	if n == 0 {
		return 1
	}
	return guardedTree(a, n-1) + guardedTree(a, n-1)
}

func GuardedTree(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		n := a.Choose("depth", 3)
		if guardedTree(a, n) != 1<<n {
			panic("wrong tree")
		}
	})
}

// A specialized leaf still uses the condition as its return value.
func depthFlag(a *schedtest.Actor, n int) bool {
	leaf := n == 0
	if leaf {
		a.Step("leaf")
		return leaf
	}
	return depthFlag(a, n-1)
}

func ReturnGuard(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		if depthFlag(a, 3) {
			a.Step("ok")
		}
	})
}
