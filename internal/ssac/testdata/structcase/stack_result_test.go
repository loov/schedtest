package structcase

import st "github.com/loov/schedtest"

func resultDepth(a *st.Actor, n int, p, q *int) *int {
	if n == 0 {
		a.Step("leaf")
		return p
	}
	x := resultDepth(a, n-1, q, p)
	a.Step("back")
	*x += n
	return p
}

// The same suspended return holds a published address at depth one
// and a fixed address at depth zero. The other writer can move the
// published array again after the actor receives the final result.
func StackResult(s *st.Scenario) {
	var fixed [2]int
	data := []int{1, 7}
	s.Group("writer", 2, func(a *st.Actor) {
		i := a.Index()
		saved := []int{1, 7 + i}
		data = saved
		view := saved[1:]
		result := resultDepth(a, 2, &saved[1], &fixed[i])
		a.Step("returned")
		if *result != 8+i || fixed[i] != 2 {
			panic("wrong recursive result")
		}
		*result += 3
		if view[0] != 11+i {
			panic("lost returned alias")
		}
	})
	s.Invariant(func() bool { return data[0] == 1 })
}
