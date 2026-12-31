package variants

import "github.com/loov/schedtest"

func moved(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) { a.Choose("pick", 2) })
}

func literal() func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) {
		s.Go("actor", func(a *schedtest.Actor) { a.Choose("pick", count()) })
	}
}
