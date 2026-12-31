package structcase

import "github.com/loov/schedtest"

func silentRoot(a *schedtest.Actor, n int, p *int) *int {
	if n == 0 {
		a.Step("leaf")
		return p
	}
	if n == 1 {
		return p
	}
	if n == 3 {
		a.Step("branch")
		return silentRoot(a, n-1, p)
	}
	y := silentRoot(a, n-1, p)
	*y++
	return y
}

// The branch at n == 3 calls n == 2, whose child returns silently.
// The stores at n == 2, 4 and 5 all run in that branch step.
func SilentRoot(s *schedtest.Scenario) {
	var data [2]int
	s.Go("caller", func(a *schedtest.Actor) {
		silentRoot(a, 5, &data[1])
	})
	s.Go("writer", func(*schedtest.Actor) { data[1] = 7 })
}
