package scalars

import "github.com/loov/schedtest"

func PageHits(s *schedtest.Scenario) {
	var hits, served int
	s.Group("handler", 4, func(a *schedtest.Actor) {
		seen := hits
		a.Step("render")
		a.Step("store")
		hits = seen + 1
		served++
	})
	s.Invariant(func() bool { return hits <= served })
}

func pause(a *schedtest.Actor) { a.Step("pause") }

func Distinguished(s *schedtest.Scenario) {
	var last int
	s.Group("worker", 2, func(a *schedtest.Actor) {
		a.Step("store")
		last = a.Index()
	})
	s.Invariant(func() bool { return last < 2 })
}

func Pause(s *schedtest.Scenario) {
	s.Go("helper", func(a *schedtest.Actor) { pause(a) })
}

func conditional(a *schedtest.Actor) {
	if a.Choose("condition", 2) != 0 {
		a.Step("conditional")
	}
}

func Conditional(s *schedtest.Scenario) {
	s.Go("", func(a *schedtest.Actor) { conditional(a) })
}

func SelectCall(s *schedtest.Scenario) {
	s.Go("", func(a *schedtest.Actor) {
		f := conditional
		if a.Choose("target", 2) != 0 {
			f = func(a *schedtest.Actor) { a.Step("other") }
		}
		f(a)
	})
}

func Unsupported(s *schedtest.Scenario) {
	s.Go("", func(a *schedtest.Actor) {
		var f func(*schedtest.Actor)
		if a.Choose("target", 2) != 0 {
			f = conditional
		}
		f(a)
	})
}

func clamp[T ~int8](v T) T { return min(max(v, -1), 0) }

func Extrema(s *schedtest.Scenario) {
	var n int8
	s.Go("limit", func(a *schedtest.Actor) {
		x := int8(a.Choose("number", 3)) - 1
		n = clamp(x)
		if (x < 0) != (n < 0) {
			panic("wrong sign")
		}
		word := "a"
		if n < 0 {
			word = "b"
		}
		if max("a", word, "a") != word {
			panic("wrong word")
		}
		a.Step("bounded")
		if n > 0 {
			panic("not clamped")
		}
	})
	s.Invariant(func() bool { return min(n, 0) == n })
}
