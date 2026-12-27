package helperflow

import st "github.com/loov/schedtest"

// Check a loop with a call per trip and a loop in a generic helper.
// Each closure owns its iteration variable but shares the caller's
// pointer, even through the local alias.
func register[T ~int](s *st.Scenario, cell *T, n int) {
	alias := cell
	for i := range n {
		if i == 1 {
			continue
		}
		s.Go("watch", func(a *st.Actor) {
			if i != 2*a.Index() || *alias != 7 {
				a.Fatal("wrong capture")
			}
			a.Step("held")
		})
	}
}

func Loop(s *st.Scenario) {
	var cell int
	for i := range 2 {
		register(s, &cell, 3*i)
	}
	cell = 7
}

// Reenter one helper at the same registration site with distinct
// cells. The caller's loop counter and variable must survive the call.
func pair(s *st.Scenario, p *int, id int) {
	if id < 0 {
		panic("negative id")
	}
	s.Go("increment", func(a *st.Actor) {
		*p++
		a.Step("incremented")
		if *p != id+1 || id != a.Index() {
			a.Fatal("wrong binding")
		}
	})
}

func Repeated(s *st.Scenario) {
	for i := range 2 {
		cell := i
		pair(s, &cell, i)
	}
}

type worker int

func workers(s *st.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id]++ })
	}
	st.Lanes(s, 0, slots)
}

func Lanes(s *st.Scenario) { workers(s) }

func selectWidth(s *st.Scenario, n int) {
	width := 1
	if n > 0 {
		width = n
	}
	s.Go("choose", func(a *st.Actor) { a.Choose("pick", width) })
}

func Width(s *st.Scenario, n int) { selectWidth(s, n) }

func Dynamic(s *st.Scenario, n int) {
	var cell int
	register(s, &cell, n)
}

func Taken(s *st.Scenario) {
	var cell int
	pair(s, &cell, -1)
}

func spin(s *st.Scenario) {
	for {
	}
}

func Endless(s *st.Scenario) { spin(s) }

func OverBudget(s *st.Scenario) {
	var cell int
	register(s, &cell, 2000)
}
