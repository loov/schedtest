package structcase

import st "github.com/loov/schedtest"

func foldTree(a *st.Actor, n, x int) int {
	if n == 0 {
		a.Step("leaf")
		return x
	}
	left := foldTree(a, n-1, 2*x)
	a.Step("middle")
	right := foldTree(a, n-1, 2*x+1)
	a.Step("join")
	return 10*left - right
}

// Each return to middle needs the parent argument for the right call.
// Each return to join needs the left result, in its original position.
func StackTreeChoice(s *st.Scenario) {
	var value int
	s.Go("caller", func(a *st.Actor) {
		n := a.Choose("depth", 3)
		value = foldTree(a, n, 1)
		a.Step("done")
	})
	s.Go("writer", func(*st.Actor) { value = -1 })
	s.Invariant(func() bool {
		return value == 0 || value == -1 || value == 1 || value == 17 || value == 297
	})
}
