package variants

import st "github.com/loov/schedtest"

func moved(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) { a.Choose("pick", 2) })
}

func literal() func(*st.Scenario) {
	return func(s *st.Scenario) {
		s.Go("actor", func(a *st.Actor) { a.Choose("pick", count()) })
	}
}
