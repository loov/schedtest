package structcase

import "github.com/loov/schedtest"

func silentChild(a *schedtest.Actor, n int) int {
	if n == 0 {
		a.Step("leaf")
		return 1
	}
	if n == 1 {
		return 2
	}
	a.Step("branch")
	return silentChild(a, n-1) + silentChild(a, n-1)
}

// Each depth-two branch returns through two silent children. The
// second branch reaches the caller's store in that same transition.
func SilentTree(s *schedtest.Scenario) {
	var x int
	s.Go("caller", func(a *schedtest.Actor) { x = silentChild(a, 3) })
	s.Go("writer", func(*schedtest.Actor) { x = -1 })
	s.Invariant(func() bool { return x == 0 || x == -1 || x == 8 })
}

// An actor with channel operations still needs separate continuations
// for each invocation, even when the helper alone can share a body.
func ChannelTree(s *schedtest.Scenario) {
	ch := make(chan int, 1)
	s.Go("caller", func(a *schedtest.Actor) {
		ch <- twiceRec(a, 3)
		if <-ch != 8 {
			panic("lost tree result")
		}
	})
}
