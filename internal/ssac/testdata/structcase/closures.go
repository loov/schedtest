package structcase

import st "github.com/loov/schedtest"

func counter(start int) func(*st.Actor, int) int {
	return func(a *st.Actor, delta int) int {
		start += delta
		a.Step("stored")
		return start
	}
}

func Closures(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		left, right := counter(2), counter(4)
		alias := left
		k := a.Choose("delta", 2)
		n := alias(a, k)
		if right(a, n) != 6+k || left(a, 2) != 4+k {
			a.Fatal("wrong captures")
		}
	})
}

func CapturedCell(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		n := a.Choose("first", 2)
		f := func(v int) int { n += v; return n }
		old := f(1)
		a.Step("pause")
		n++
		if f(2) != old+3 {
			a.Fatal("stale cell")
		}
	})
}

func SwitchClosure(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		f := counter(3)
		k := a.Choose("swap", 2)
		if k != 0 {
			f = counter(2)
		}
		a.Step("selected")
		n := f(a, 3)
		if n != 6-k || f(a, 2) != 8-k {
			a.Fatal("wrong function")
		}
	})
}

func SharedClosure(s *st.Scenario) {
	var f func(*st.Actor, int) int
	s.Go("publish", func(a *st.Actor) { f = counter(1) })
	s.Go("call", func(a *st.Actor) {
		if f != nil {
			f(a, 3)
		}
	})
}

func closureInLoop(s *st.Scenario) {
	s.Go("repeat", func(a *st.Actor) {
		for i := range 2 {
			f := counter(i)
			f(a, 1)
		}
	})
}

func ActorCapture(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		n := a.Choose("start", 2)
		f := func(v int) int {
			n += v
			a.Step("updated")
			return n + a.Index()
		}
		old := f(3)
		a.Step("pause")
		if f(2) != old+2 {
			a.Fatal("wrong actor")
		}
	})
}

func replaceActor(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		f := func() { a.Step("pause") }
		a = nil
		f()
	})
}

func writeActor(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		f := func() { a = nil }
		f()
		a.Step("pause")
	})
}

func leakActor(s *st.Scenario) {
	s.Go("actor", func(a *st.Actor) {
		f := func() { a.Step("pause") }
		rebind(&a)
		f()
	})
}

func rebind(p **st.Actor) { *p = nil }
