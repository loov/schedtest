package variants

import st "github.com/loov/schedtest"

func setup(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) { a.Choose("pick", count()) })
}
