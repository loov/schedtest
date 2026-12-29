package redirect

import st "github.com/loov/schedtest"

// Share the absolute filename with a setup in the importing package.
//
//line ../physical.go:90:1
func Imported(s *st.Scenario) {
	s.Go("remote", func(a *st.Actor) { a.Choose("pick", 5) })
}

//line ../physical.go:100:1
func Overlap(s *st.Scenario) {
	s.Go("remote", func(a *st.Actor) { a.Choose("pick", 7) })
}
