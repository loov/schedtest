package structcase

import st "github.com/loov/schedtest"

// Every call, including each leaf, must pause exactly once. Moving the
// guard prefix into the parent and sharing its body would repeat it.
func guardedTree(a *st.Actor, n int) int {
	a.Step("before")
	if n == 0 {
		return 1
	}
	return guardedTree(a, n-1) + guardedTree(a, n-1)
}

func GuardedTree(s *st.Scenario) {
	s.Go("caller", func(a *st.Actor) {
		n := a.Choose("depth", 3)
		if guardedTree(a, n) != 1<<n {
			panic("wrong tree")
		}
	})
}
