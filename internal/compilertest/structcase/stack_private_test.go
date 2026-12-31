package structcase

import "github.com/loov/schedtest"

func privateDepth(a *schedtest.Actor, n int, p, q *int) int {
	if n == 0 {
		a.Step("leaf")
		return 0
	}
	x := privateDepth(a, n-1, q, p)
	*p += n
	value := *p
	a.Step("wrote")
	return x + value
}

// The leaf has no use for the array. Only pending writes in the
// callers can keep it alive at either pause.
func StackPrivate(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		n := a.Choose("depth", 3)
		var data [2]int
		data[0], data[1] = 5, 7
		sum := privateDepth(a, n, &data[1], &data[1])
		if n == 0 && sum != 0 || n == 1 && sum != 8 || n == 2 && sum != 18 {
			panic("lost private data")
		}
	})
}

// One parameter refers to a published array at depth zero and to a
// private one at depth one. The private array dies on the first pop,
// even if a different writer has moved the published array.
func StackMixed(s *schedtest.Scenario) {
	data := []int{1, 7}
	s.Group("writer", 2, func(a *schedtest.Actor) {
		saved := []int{1, 7 + a.Index()}
		data = saved
		var local [2]int
		local[0], local[1] = 11, 13+a.Index()
		sum := privateDepth(a, 2, &saved[1], &local[1])
		if sum != 23+2*a.Index() {
			panic("wrong private or published element")
		}
	})
	s.Invariant(func() bool { return data[0] == 1 })
}
