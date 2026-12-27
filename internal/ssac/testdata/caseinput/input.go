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

// Conditional uses the same branch to initialize the world and size the group.
func Conditional(s *st.Scenario, x *input) {
	workers := 1
	alias := x
	if x.Count < x.Next && x.Next <= 3 {
		workers = x.Next
		alias.Got = x.Count - 1
	} else if x.Count%2 == 0 {
		workers = 2
		x.Got = 1
	}
	s.Group("worker", workers, func(a *st.Actor) {
		a.Step("ready")
		x.Got++
	})
}
