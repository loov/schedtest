package structcase

import "github.com/loov/schedtest"

func pickDepth(a *schedtest.Actor, n int, p, q *int) *int {
	if n == 0 {
		a.Step("leaf")
		return p
	}
	x := pickDepth(a, n-1, q, p)
	if a.Choose("keep", 2) == 0 {
		return x
	}
	return p
}

// Both arrays may escape, but only one address is published. Step
// after the store so the collector can drop the unselected array.
func PublishDepth(s *schedtest.Scenario) {
	var sink [1]*int
	s.Go("caller", func(a *schedtest.Actor) {
		left, right := []int{1, 7}, []int{2}
		p := pickDepth(a, 2, &left[1], &right[0])
		sink[0] = p
		before := *p
		a.Step("published")
		*sink[0]++
		if *p != before+1 {
			panic("lost published return")
		}
	})
}
