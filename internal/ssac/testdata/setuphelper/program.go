package setuphelper

import st "github.com/loov/schedtest"

func register[T ~int](s *st.Scenario, p *T, initial T) {
	alias := p
	s.Go("change", func(a *st.Actor) {
		if *alias != initial {
			a.Fatal("wrong capture")
		}
		*alias++
		a.Step("held")
		if *alias != initial+1 {
			a.Fatal("unexpected write")
		}
	})
}

func forward(s *st.Scenario, p *int, n int) {
	register(s, p, n)
}

func Distinct(s *st.Scenario) {
	for i := range 2 {
		cell := i
		forward(s, &cell, i)
	}
}

type state struct{ n int }

func add(s *st.Scenario, p, q *state) {
	s.Go("add", func(a *st.Actor) {
		p.n++
		a.Step("check")
		if q.n == 0 {
			a.Fatal("separated aliases")
		}
	})
	s.Invariant(func() bool { return q.n <= 2 })
}

func Shared(s *st.Scenario) {
	var v state
	add(s, &v, &v)
	add(s, &v, &v)
}

func reassign(s *st.Scenario, p, q *int) {
	s.Go("write", func(*st.Actor) { *p++ })
	p = q
}

func Mutable(s *st.Scenario) {
	var x, y int
	reassign(s, &x, &y)
}

func change(s *st.Scenario, p, q *int) {
	s.Go("write", func(*st.Actor) { p = q })
}

func CapturedStore(s *st.Scenario) {
	var x, y int
	change(s, &x, &y)
}

func recurse(s *st.Scenario) { recurse(s) }

func Recursive(s *st.Scenario) { recurse(s) }

func branch(s *st.Scenario, flag bool) {
	if flag {
		s.Go("maybe", func(*st.Actor) {})
	}
}

func Branch(s *st.Scenario) { branch(s, true) }

func Nil(s *st.Scenario) { register[int](s, nil, 0) }
