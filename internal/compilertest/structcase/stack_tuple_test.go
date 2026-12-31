package structcase

import "github.com/loov/schedtest"

func tupleDepth(a *schedtest.Actor, n int, p, q *int) (*int, int, *int) {
	if n == 0 {
		a.Step("leaf")
		return p, 1, q
	}
	x, k, y := tupleDepth(a, n-1, q, p)
	a.Step("back")
	*x += n
	*y += 2 * n
	return y, k + n, x
}

// Each call retains a different pointer result. Both identify the
// published element even if collection moves it during the return.
func StackTupleCallers(s *schedtest.Scenario) {
	var fixed [2]int
	data := []int{1, 7}
	s.Group("writer", 2, func(a *schedtest.Actor) {
		i := a.Index()
		saved := []int{1, 7 + i}
		data = saved
		first, v, _ := tupleDepth(a, 1, &saved[1], &fixed[i])
		_, w, last := tupleDepth(a, 2, &fixed[i], &saved[1])
		a.Step("returned")
		if v != 2 || w != 4 || *first != 13+i || fixed[i] != 6 {
			panic("wrong recursive tuple")
		}
		*last += 3
		if *first != 16+i {
			panic("lost tuple alias")
		}
	})
	s.Invariant(func() bool { return data[0] == 1 })
}

// The first call discards the entire tuple and the second discards
// just the scalar. Both sets of writes must reach the same elements.
func StackDiscardTuple(s *schedtest.Scenario) {
	var left, right [2]int
	s.Go("caller", func(a *schedtest.Actor) {
		tupleDepth(a, 2, &left[1], &right[0])
		x, _, y := tupleDepth(a, 1, &left[1], &right[0])
		a.Step("returned")
		if *x != 7 || *y != 5 || left[1] != 7 || right[0] != 5 {
			panic("lost effects of a discarded tuple")
		}
	})
}
