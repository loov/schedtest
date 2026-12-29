package linepaths

import st "github.com/loov/schedtest"

func local(s *st.Scenario) {
	s.Go("local", func(a *st.Actor) { a.Choose("pick", 4) })
}

//line physical.go:100:1
func overlap(s *st.Scenario) {
	s.Go("local", func(a *st.Actor) { a.Choose("pick", 6) })
}
