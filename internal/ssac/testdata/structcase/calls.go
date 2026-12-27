package structcase

import (
	st "github.com/loov/schedtest"
)

func split[T ~int](a *st.Actor, n T) (T, bool) {
	first := a.Choose("first", 2)
	a.Step("between")
	return n + T(first), first != 0
}

func double(a *st.Actor, n int) (bool, int) {
	v, ok := split(a, n)
	a.Step("save")
	return ok, v * 2
}

// Two copies of the same call site must have distinct result registers.
// Keep both results from the first alive through the second call.
func Multi(s *st.Scenario) {
	s.Go("pair", func(a *st.Actor) {
		ok, x := double(a, 1)
		other, y := double(a, 3)
		a.Step("check")
		if (x == 4) != ok || (y == 8) != other || x < 2 || x > 4 || y < 6 || y > 8 {
			a.Fatal("wrong return")
		}
	})
}

func Ignored(s *st.Scenario) {
	s.Go("pair", func(a *st.Actor) {
		total := 0
		for i := range 2 {
			v, _ := split(a, i)
			total += v
		}
		split(a, 0)
		if total < 1 || total > 3 {
			a.Fatal("wrong sum")
		}
	})
}

func addressPair(a *st.Actor, n *int) (int, *int) {
	a.Step("pointer")
	return *n, n
}

func PointerResult(s *st.Scenario) {
	var n int
	s.Go("pointer", func(a *st.Actor) { _, p := addressPair(a, &n); *p = 2 })
}
