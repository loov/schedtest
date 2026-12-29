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
