package redirect

import "github.com/loov/schedtest"

// Share the absolute filename with a setup in the importing package.
//
//line ../physical.go:90:1
func Imported(s *schedtest.Scenario) {
	s.Go("remote", func(a *schedtest.Actor) { a.Choose("pick", 5) })
}

//line ../physical.go:100:1
func Overlap(s *schedtest.Scenario) {
	s.Go("remote", func(a *schedtest.Actor) { a.Choose("pick", 7) })
}
