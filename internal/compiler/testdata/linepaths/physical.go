package linepaths

import "github.com/loov/schedtest"

func local(s *schedtest.Scenario) {
	s.Go("local", func(a *schedtest.Actor) { a.Choose("pick", 4) })
}

//line physical.go:100:1
func overlap(s *schedtest.Scenario) {
	s.Go("local", func(a *schedtest.Actor) { a.Choose("pick", 6) })
}
