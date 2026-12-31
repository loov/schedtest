package structcase

import "github.com/loov/schedtest"

func callOnce[T any](f func(T) T, v T) T { return f(v) }

func forwardInt(f func(int) int, n int) int { return callOnce(f, n) }

func Callback(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		total := a.Choose("start", 2)
		f := func(n int) int { total += n; a.Step("add"); return total }
		alias := f
		first := forwardInt(alias, 1)
		total++
		if forwardInt(f, 2) != first+3 {
			panic("stale capture")
		}
	})
}

func plusOne(n int) int { return n + 1 }

func SelectedCallback(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		n := 3
		f := func(x int) int { return n + x }
		pick := a.Choose("pick", 2)
		if pick != 0 {
			f = plusOne
		}
		a.Step("chosen")
		n++
		if forwardInt(f, 2) != 6-3*pick {
			panic("wrong function")
		}
	})
}

func wrapInt(f func(int) int) func(int) int {
	return func(n int) int { return forwardInt(f, n) + 1 }
}

func WrappedCallback(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		n := a.Choose("pick", 2)
		inc := wrapInt(plusOne)
		add := wrapInt(func(x int) int { n += x; return n })
		a.Step("before")
		for i := range 2 {
			n++
			old := n
			if add(i) != old+i+1 || inc(i) != i+2 {
				panic("wrong binding")
			}
			a.Step("after")
		}
	})
}

func changeInt(f func(int) int) {
	update := func() { f = plusOne }
	update()
	f(1)
}

func ReplaceCallback(s *schedtest.Scenario) {
	s.Go("actor", func(*schedtest.Actor) { changeInt(func(x int) int { return x }) })
}

func resetInt(f *func(int) int) { *f = plusOne }

func escapeInt(f func(int) int) int {
	alias := &f
	resetInt(alias)
	return f(1)
}

func EscapeCallback(s *schedtest.Scenario) {
	s.Go("actor", func(*schedtest.Actor) { _ = escapeInt(plusOne) })
}

func NilCallback(s *schedtest.Scenario) {
	s.Go("actor", func(*schedtest.Actor) { _ = forwardInt(nil, 1) })
}

func callIf(enabled bool, n *int, _ int, f func()) {
	*n++
	if enabled {
		f()
	}
	*n++
}

func GuardedCallback(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) {
		n := 0
		arg := func() int { n++; return n }
		callIf(false, &n, arg(), func() { n += 100 })
		callIf(true, &n, 0, func() { n *= 2; a.Step("ran") })
		k := a.Choose("flag", 2)
		callIf(k != 0, &n, 0, func() { n += 10 })
		if n != 11+10*k || arg() != 12+10*k {
			panic("wrong guard")
		}
	})
}

func CallbackSites(s *schedtest.Scenario) {
	n := 0
	s.Go("caller", func(a *schedtest.Actor) {
		add := func() { n++; a.Step("add") }
		for range 2 {
			invokeThen(add, true)
		}
		invokeThen(func() { n *= 2; a.Step("double") }, false)
		invokeThen(add, true)
		if n != 5 {
			panic("wrong callback")
		}
	})
}

func accumulator[T ~int](start, scale T) func(T) T {
	return func(v T) T {
		start += scale * v
		return start
	}
}

func InterleavedClosures(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		left := accumulator(1, 2)
		right := accumulator(5, 3)
		alias := left
		first := left(1)
		a.Step("held")
		if first != 3 || right(2) != 11 || alias(2) != 7 || right(1) != 14 {
			panic("mixed captures")
		}
	})
}

func RepeatedClosure(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		for i := range 2 {
			f := accumulator(i, 2)
			a.Step("held")
			if f(1) != i+2 {
				panic("stale capture")
			}
		}
	})
}
