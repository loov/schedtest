package caseinput

import "github.com/loov/schedtest"

func GrowingGroup(s *schedtest.Scenario, n int) {
	s.Group("prefix", 2, func(*schedtest.Actor) {})
	s.Group("workers", n, func(a *schedtest.Actor) { a.Step("pause") })
}
