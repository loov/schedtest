package structcase

import "github.com/loov/schedtest"

func rotateDepth(a *schedtest.Actor, n int, p, q, r *int) *int {
	if n == 0 {
		a.Step("leaf")
		*p++
		return p
	}
	child := rotateDepth(a, n-1, q, r, p)
	a.Step("back")
	*child += n
	return child
}

// After two rotations and two full cycles the leaf writes right. Keep its
// result live across a second call that cannot reach the writer's array.
func PointerDepth(s *schedtest.Scenario) {
	var left, middle, right [3]int
	s.Go("caller", func(a *schedtest.Actor) {
		first := rotateDepth(a, 8, &left[2], &middle[0], &right[1])
		second := rotateDepth(a, 1, &left[2], &middle[0], &left[0])
		a.Step("first")
		*first += 10
		a.Step("second")
		*second += 20
	})
	s.Go("writer", func(*schedtest.Actor) { right[1] *= 2 })
}

// The leaf returns (p, q), one call returns (p, p), and deeper calls
// return (q, p). The first result gains q through the child's second.
func crossDepth(a *schedtest.Actor, n int, p, q *int) (*int, *int) {
	if n == 0 {
		a.Step("leaf")
		return p, q
	}
	x, y := crossDepth(a, n-1, q, p)
	a.Step("back")
	*x += n
	return y, p
}

func PointerResults(s *schedtest.Scenario) {
	var left, right [2]int
	s.Go("caller", func(a *schedtest.Actor) {
		x, y := crossDepth(a, 5, &left[0], &right[1])
		a.Step("first")
		*x += 10
		a.Step("second")
		*y += 20
	})
	s.Go("writer", func(*schedtest.Actor) { right[1] *= 2 })
}
