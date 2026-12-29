package linepaths

import st "github.com/loov/schedtest"

//line a/setup.go:10:1
func first(s *st.Scenario) {
	s.Go("one", func(*st.Actor) {})
}

//line b/setup.go:10:1
func second(s *st.Scenario) {
	s.Go("two", func(*st.Actor) { panic("second") })
}

//line a/setup.go:10:1
var inline = func(s *st.Scenario) {
	s.Go("inline", func(a *st.Actor) { a.Choose("pick", 2) })
}

//line virtual.go:88:1
func withInput(s *st.Scenario, n int) {
	s.Go("case", func(*st.Actor) {
		if n != 7 {
			panic("input")
		}
	})
}

//line :23
func unnamed(s *st.Scenario) {
	s.Go("unnamed", func(a *st.Actor) { a.Choose("pick", 3) })
}
