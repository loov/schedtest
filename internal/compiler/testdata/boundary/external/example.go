package external

import "github.com/loov/schedtest"

func Named(s *schedtest.Scenario) {
	s.Go("named", func(a *schedtest.Actor) { a.Step("enter") })
}
