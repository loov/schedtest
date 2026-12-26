package binding_test

import st "github.com/loov/schedtest"

func table(s *st.Scenario, n int) {
	s.Go("actor", func(a *st.Actor) {
		a.Step("yield")
		if n != 11 {
			panic("stale")
		}
	})
}
