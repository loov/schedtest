package structcase

import "github.com/loov/schedtest"

// The first return needs both parameters for the other call. The
// second return needs only the left result, which may have moved.
func treeEnds(a *schedtest.Actor, n int, p, q *int) (*int, int) {
	if n == 0 {
		a.Step("leaf")
		return p, *p
	}
	left, x := treeEnds(a, n-1, q, p)
	right, y := treeEnds(a, n-1, p, q)
	*left += n
	return right, x*10 + y
}

func StackTreeRoots(s *schedtest.Scenario) {
	var fixed [2]int
	data := []int{1, 7}
	s.Group("writer", 2, func(a *schedtest.Actor) {
		i := a.Index()
		fixed[i] = 3
		saved := []int{1, 7 + i}
		data = saved
		last, value := treeEnds(a, 2, &saved[1], &fixed[i])
		a.Step("returned")
		if *last != 8+i || fixed[i] != 6 || value != 768+101*i {
			panic("wrong tree result")
		}
		*last += 10
	})
	s.Invariant(func() bool { return data[0] == 1 })
}

func consumeTree(a *schedtest.Actor, n int, p, q *int) int {
	if n == 0 {
		a.Step("leaf")
		return *p
	}
	first := consumeTree(a, n-1, p, q)
	*p += 2
	return first + consumeTree(a, n-1, q, q)
}

// Neither the suspended caller nor the second leaf needs the first
// array. Its base and offset are both zero, just like an inactive slot.
func StackTreePrivate(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		var left, right [2]int
		left[0], right[1] = 11, 13
		if consumeTree(a, 1, &left[0], &right[1]) != 24 {
			panic("wrong tree sum")
		}
	})
}

// A caller holds the result of the left subtree across a second
// subtree. The saved address alternates between a published slice
// and a fixed array at a different offset.
func DeepTreeRoots(s *schedtest.Scenario) {
	var fixed [2]int
	data := []int{1, 7}
	s.Go("caller", func(a *schedtest.Actor) {
		fixed[0] = 3
		saved := []int{1, 7}
		data = saved
		last, value := treeEnds(a, 5, &saved[1], &fixed[0])
		a.Step("returned")
		*last += 10
		if saved[1] != 43 || fixed[0] != 34 || value != 999523 {
			panic("lost tree root")
		}
	})
	s.Invariant(func() bool { return data[0] == 1 })
}

// Passing a returned pointer into the same helper prevents sharing
// both calls, even when the earlier one only takes indexed addresses.
func ForwardTreeRoot(s *schedtest.Scenario) {
	var fixed [2]int
	s.Go("caller", func(a *schedtest.Actor) {
		p, _ := treeEnds(a, 4, &fixed[1], &fixed[0])
		q, _ := treeEnds(a, 0, p, &fixed[0])
		*q++
	})
}
