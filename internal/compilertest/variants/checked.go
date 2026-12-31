package variants

import "github.com/loov/schedtest"

//schedtest:requires n > 0
func positive(n int) int { return n }

func checkedLiteral() func(*schedtest.Scenario) {
	return func(s *schedtest.Scenario) {
		s.Go("actor", func(a *schedtest.Actor) { a.Choose("pick", positive(2)) })
	}
}
