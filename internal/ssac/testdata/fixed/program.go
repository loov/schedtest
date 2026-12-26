package fixed

import "github.com/loov/schedtest"

func PageHits(s *schedtest.Scenario) {
	var hits, served int
	s.Group("handler", 4, func(a *schedtest.Actor) {
		seen := hits
		a.Step("render")
		a.Step("store")
		hits = seen + 1
		served++
	})
	s.Invariant(func() bool { return hits <= served })
}

func missing(a *schedtest.Actor) { a.Step("not linked") }

func Unsupported(s *schedtest.Scenario) {
	s.Go("", func(a *schedtest.Actor) { missing(a) })
}
