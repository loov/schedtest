package setupglobal

import "github.com/loov/schedtest"

var total = 47

// Registration does not read the global. The actor sees the last
// store in setup, including the read-modify-write inside a loop.
func Reset(s *schedtest.Scenario) {
	s.Go("choose", func(a *schedtest.Actor) {
		total += a.Choose("width", total)
	})
	reset(s)
	total++
	s.Invariant(func() bool { return total == 2 || total == 3 })
}

func reset(s *schedtest.Scenario) {
	total = -1
	for range 2 {
		total++
	}
}

func increment[T ~int | ~uint8](p *T) { *p++ }

func register(s *schedtest.Scenario, alias *int, read func() int) {
	s.Go("write", func(a *schedtest.Actor) {
		increment(alias)
		a.Step("between")
		total = read() + 1
	})
	s.Go("read", func(a *schedtest.Actor) { a.Choose("seen", read()) })
}

func Relay(s *schedtest.Scenario) {
	total = 1
	register(s, &total, func() int { return total })
}

func Width(s *schedtest.Scenario, n int) {
	total = 1
	if n > 0 {
		total = n
	}
	s.Go("choose", func(a *schedtest.Actor) {
		total += a.Choose("width", total)
		a.Step("next")
		a.Choose("again", total)
	})
}

// Packing the workers removes fields preceding the global.
func Lanes(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range 2 {
		s.Go("worker", func(*schedtest.Actor) {
			slots[i]++
			total += slots[i]
		})
	}
	total = 0
	s.Lanes(0, slots)
}

func ActorOnly(s *schedtest.Scenario) {
	s.Go("read", func(a *schedtest.Actor) { a.Choose("old", total) })
}

func HelperOnly(s *schedtest.Scenario) {
	register(s, new(int), func() int { return total })
}

func Before(s *schedtest.Scenario) {
	old := total
	total = 1
	s.Go("read", func(a *schedtest.Actor) { a.Choose("old", old) })
}

func Conditional(s *schedtest.Scenario, n int) {
	if n > 0 {
		total = n
	}
	s.Go("read", func(a *schedtest.Actor) { a.Choose("old", total) })
}

var array [2]int

func Composite(s *schedtest.Scenario) {
	array = [2]int{}
	s.Go("write", func(*schedtest.Actor) { array[0]++ })
}
