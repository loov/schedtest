package setupglobal

import st "github.com/loov/schedtest"

var total = 47

// Registration does not read the global. The actor sees the last
// store in setup, including the read-modify-write inside a loop.
func Reset(s *st.Scenario) {
	s.Go("choose", func(a *st.Actor) {
		total += a.Choose("width", total)
	})
	reset(s)
	total++
	s.Invariant(func() bool { return total == 2 || total == 3 })
}

func reset(s *st.Scenario) {
	total = -1
	for range 2 {
		total++
	}
}

func increment[T ~int | ~uint8](p *T) { *p++ }

func register(s *st.Scenario, alias *int, read func() int) {
	s.Go("write", func(a *st.Actor) {
		increment(alias)
		a.Step("between")
		total = read() + 1
	})
	s.Go("read", func(a *st.Actor) { a.Choose("seen", read()) })
}

func Relay(s *st.Scenario) {
	total = 1
	register(s, &total, func() int { return total })
}

func Width(s *st.Scenario, n int) {
	total = 1
	if n > 0 {
		total = n
	}
	s.Go("choose", func(a *st.Actor) {
		total += a.Choose("width", total)
		a.Step("next")
		a.Choose("again", total)
	})
}

// Packing the workers removes fields preceding the global.
func Lanes(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range 2 {
		s.Go("worker", func(*st.Actor) {
			slots[i]++
			total += slots[i]
		})
	}
	total = 0
	st.Lanes(s, 0, slots)
}

func ActorOnly(s *st.Scenario) {
	s.Go("read", func(a *st.Actor) { a.Choose("old", total) })
}

func HelperOnly(s *st.Scenario) {
	register(s, new(int), func() int { return total })
}

func Before(s *st.Scenario) {
	old := total
	total = 1
	s.Go("read", func(a *st.Actor) { a.Choose("old", old) })
}

func Conditional(s *st.Scenario, n int) {
	if n > 0 {
		total = n
	}
	s.Go("read", func(a *st.Actor) { a.Choose("old", total) })
}

var array [2]int

func Composite(s *st.Scenario) {
	array = [2]int{}
	s.Go("write", func(*st.Actor) { array[0]++ })
}
