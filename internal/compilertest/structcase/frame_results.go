package structcase

import "github.com/loov/schedtest"

func orderElements[T ~int](a *schedtest.Actor, x, y *T) (*T, int, *T) {
	if a.Choose("order", 2) == 0 {
		return x, 0, y
	}
	return y, 1, x
}

// Keep both aliases alive through a second call that discards its
// results. Each address must come from the same return as the index.
func FrameAddresses(s *schedtest.Scenario) {
	data := []int{1, 7}
	s.Go("caller", func(a *schedtest.Actor) {
		p, i, q := orderElements(a, &data[0], &data[1])
		orderElements(a, &data[1], &data[0])
		a.Step("write")
		*p = 11
		*q = 13
		if data[i] != 11 || data[1-i] != 13 {
			panic("wrong elements")
		}
	})
}

func pairFault(a *schedtest.Actor, v int) (int, bool) {
	a.Step("before fault")
	if v == 1 {
		panic("fault in callee")
	}
	return v + 3, true
}

func FramePairFault(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		v := a.Choose("input", 2)
		n, ok := pairFault(a, v)
		if !ok || n != v+3 {
			panic("wrong result")
		}
	})
}
