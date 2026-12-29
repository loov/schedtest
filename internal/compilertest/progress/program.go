package progress

import st "github.com/loov/schedtest"

func always() bool { return true }

func Change(s *st.Scenario, want int) {
	x := 0
	s.Eventually(func() bool { return x == want })
	s.Go("change", func(a *st.Actor) {
		x = 1
		a.Step("between")
		x = 2
	})
}

func Responses(s *st.Scenario) {
	x := 0
	s.Invariant(func() bool { return x <= 2 })
	s.Eventually(func() bool { return x == 1 })
	s.LeadsTo("start", always, func() bool { return x != 0 })
	s.LeadsTo("finish", func() bool { return x == 1 }, func() bool { return x == 2 })
	s.Go("change", func(a *st.Actor) {
		x = 1
		a.Step("between")
		x = 2
	})
}

func Duplicate(s *st.Scenario) {
	s.Eventually(always)
	s.Eventually(always)
	s.Go("change", func(a *st.Actor) {})
}

func increment(p *int) bool { *p++; return true }

func WriteTrigger(s *st.Scenario) {
	x := 0
	s.LeadsTo("write", func() bool { return increment(&x) }, always)
	s.Go("change", func(a *st.Actor) { x++ })
}

func WriteResponse(s *st.Scenario) {
	x := 0
	s.LeadsTo("write", always, func() bool { x++; return true })
	s.Go("change", func(a *st.Actor) { x++ })
}

func WriteArray(s *st.Scenario) {
	var values [2]int
	s.Predicate("array", func() bool { values[0]++; return true })
	s.Go("change", func(a *st.Actor) { values[1]++ })
}
