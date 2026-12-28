package variants

import st "github.com/loov/schedtest"

//schedtest:requires n > 0
func positive(n int) int { return n }

func checkedLiteral() func(*st.Scenario) {
	return func(s *st.Scenario) {
		s.Go("actor", func(a *st.Actor) { a.Choose("pick", positive(2)) })
	}
}
