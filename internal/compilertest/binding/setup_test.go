package binding_test

import "github.com/loov/schedtest"

func table(s *schedtest.Scenario, n int) {
	s.Go("actor", func(a *schedtest.Actor) {
		a.Step("yield")
		if n != 11 {
			panic("stale")
		}
	})
}
