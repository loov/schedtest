package external

import st "github.com/loov/schedtest"

func Named(s *st.Scenario) {
	s.Go("named", func(a *st.Actor) { a.Step("enter") })
}
