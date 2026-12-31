package linepaths

import "github.com/loov/schedtest"

//line a/setup.go:10:1
func first(s *schedtest.Scenario) {
	s.Go("one", func(*schedtest.Actor) {})
}

//line b/setup.go:10:1
func second(s *schedtest.Scenario) {
	s.Go("two", func(*schedtest.Actor) { panic("second") })
}

//line a/setup.go:10:1
var inline = func(s *schedtest.Scenario) {
	s.Go("inline", func(a *schedtest.Actor) { a.Choose("pick", 2) })
}

//line virtual.go:88:1
func withInput(s *schedtest.Scenario, n int) {
	s.Go("case", func(*schedtest.Actor) {
		if n != 7 {
			panic("input")
		}
	})
}

//line :23
func unnamed(s *schedtest.Scenario) {
	s.Go("unnamed", func(a *schedtest.Actor) { a.Choose("pick", 3) })
}
