package structcase

import "github.com/loov/schedtest"

type answer[T any] struct {
	Value T
	OK    bool
}

func makeReply[T ~int](a *schedtest.Actor, v T) answer[T] {
	if a.Choose("present", 2) == 0 {
		return answer[T]{}
	}
	r := answer[T]{Value: v}
	a.Step("built")
	r.OK = true
	return r
}

func forward(a *schedtest.Actor, v int) answer[int] { return makeReply(a, v) }

func Records(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		x := forward(a, 11)
		saved := x
		x.Value = 99
		y := forward(a, 13)
		a.Step("inspect")
		if x.Value != 99 || x.OK != saved.OK || saved.OK && saved.Value != 11 || !saved.OK && saved.Value != 0 || y.OK && y.Value != 13 || !y.OK && y.Value != 0 {
			panic("stale result")
		}
	})
}

func RecordClosure(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		k := a.Choose("input", 2)
		get := func() answer[int] { return answer[int]{7 + k, true} }
		v := get()
		k = 9
		a.Step("again")
		if v.Value < 7 || v.Value > 8 || !v.OK || get().Value != 16 {
			panic("shared result")
		}
	})
}

func bump(v answer[int]) (answer[int], int) {
	n := v.Value
	v.Value++
	return v, n
}

func RecordLoop(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		for i := range 2 {
			r := answer[int]{i, true}
			next, before := bump(r)
			a.Step("saved")
			if before != i || next.Value != i+1 || !next.OK || r.Value != i {
				panic("lost result")
			}
		}
	})
}

func BranchWrite(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		x := forward(a, 2)
		if a.Choose("edit", 2) > 0 {
			x.Value = 1
		}
		if x.Value == 3 {
			panic("bad result")
		}
	})
}

func EscapeField(s *schedtest.Scenario) {
	var saved *int
	s.Go("caller", func(a *schedtest.Actor) {
		x := forward(a, 7)
		saved = &x.Value
	})
	s.Go("reader", func(*schedtest.Actor) {
		if saved != nil && *saved == 9 {
			panic("bad result")
		}
	})
}

func pointerReply() answer[*int] { v := 3; return answer[*int]{&v, true} }

func RecordPointer(s *schedtest.Scenario) {
	s.Go("caller", func(*schedtest.Actor) {
		if *pointerReply().Value != 3 {
			panic("bad result")
		}
	})
}

func RecordAlias(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		x := forward(a, 3)
		edit := func() { x.Value++ }
		edit()
		if x.Value == 5 {
			panic("bad result")
		}
	})
}
