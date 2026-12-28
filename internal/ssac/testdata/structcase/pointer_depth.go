package structcase

import st "github.com/loov/schedtest"

func rotateDepth(a *st.Actor, n int, p, q, r *int) *int {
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
func PointerDepth(s *st.Scenario) {
	var left, middle, right [3]int
	s.Go("caller", func(a *st.Actor) {
		first := rotateDepth(a, 8, &left[2], &middle[0], &right[1])
		second := rotateDepth(a, 1, &left[2], &middle[0], &left[0])
		a.Step("first")
		*first += 10
		a.Step("second")
		*second += 20
	})
	s.Go("writer", func(*st.Actor) { right[1] *= 2 })
}
