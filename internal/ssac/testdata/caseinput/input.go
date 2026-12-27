package caseinput

import st "github.com/loov/schedtest"

type input struct {
	Count, Next, Limit int
	Got                int
}

func (x *input) Invariant() bool { return x.Got <= x.Limit }

// The change can happen before the call, while it is parked or after it.
func Pick(s *st.Scenario, x *input) {
	alias := x
	s.Go("pick", func(a *st.Actor) {
		i := a.Choose("index", x.Count)
		alias.Got = i
	})
	s.Go("change", func(*st.Actor) { x.Count = x.Next })
}
