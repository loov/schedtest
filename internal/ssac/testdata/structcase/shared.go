package structcase

import st "github.com/loov/schedtest"

// Both invocations can suspend with the same argument. The first
// return writes x. The second needs the first result and writes y.
func SharedReturns(s *st.Scenario) {
	var x, y int
	s.Go("caller", func(a *st.Actor) {
		n := a.Choose("input", 2)
		first := pick(a, n)
		x = first
		second := pick(a, 1)
		y = first + second
		a.Step("done")
	})
	s.Invariant(func() bool {
		return 0 <= x && x <= 3 && (y == 0 || y-x == 1 || y-x == 3)
	})
}
