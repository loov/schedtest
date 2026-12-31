package caseinput

import st "github.com/loov/schedtest"

func GrowingGroup(s *st.Scenario, n int) {
	s.Group("prefix", 2, func(*st.Actor) {})
	s.Group("workers", n, func(a *st.Actor) { a.Step("pause") })
}
