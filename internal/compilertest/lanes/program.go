package lanes

import "github.com/loov/schedtest"

type worker int
type alias = worker

// Marks, values and a saved local must stay with their worker when
// the key swaps two rows. A value of zero alone cannot identify a row.
func Pairs(s *schedtest.Scenario) {
	marks := make([]bool, 2)
	values := make([]int, 2)
	for i := range alias(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			v := a.Choose("value", 2)
			marks[i] = a.Choose("mark", 2) == 1
			a.Step("apply")
			values[i] = v
		})
	}
	s.Lanes(0, marks)
	s.Lanes(0, values)
}

// Workers zero and two start alike. Once the middle worker overwrites
// its initial value, it can also match another worker.
func Shapes(s *schedtest.Scenario) {
	data := []int{0, 1, 0}
	for i := range worker(3) {
		s.Go("work", func(a *schedtest.Actor) {
			data[i] = a.Choose("value", 2)
		})
	}
	s.Lanes(0, data)
}

func Offset(s *schedtest.Scenario) {
	var total int
	s.Go("first", func(a *schedtest.Actor) { total++ })
	data := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) { data[i] = total; a.Step("read"); total += data[i] })
	}
	s.Invariant(func() bool { return total <= 4 })
	s.Lanes(1, data)
}

func Group(s *schedtest.Scenario) {
	data := make([]int, 3)
	s.Group("work", 3, func(a *schedtest.Actor) { data[a.Index()]++; a.Step("observe") })
	s.Lanes(0, data)
}

func Other(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("other", func(a *schedtest.Actor) { slots[1-i]++ })
	}
	s.Lanes(0, slots)
}
func Observer(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) { slots[i]++ })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		if slots[0] == 1 {
			panic("read")
		}
	})
	s.Lanes(0, slots)
}
func Check(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) { slots[i]++ })
	}
	s.Invariant(func() bool { return slots[0] == 0 })
	s.Lanes(0, slots)
}
func Mutable(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) { slots[i]++; i++ })
	}
	s.Lanes(0, slots)
}
func Rebind(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) { slots[i]++; slots = make([]int, 2) })
	}
	s.Lanes(0, slots)
}
func escape(i worker) int { return int(i) }
func Escaping(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) { slots[i] = escape(i) })
	}
	s.Lanes(0, slots)
}
func Pointer(s *schedtest.Scenario) {
	slots := make([]int, 2)
	var p *int
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) { p = &slots[i]; *p++ })
	}
	s.Lanes(0, slots)
}
func Alias(s *schedtest.Scenario) {
	slots := make([]int, 2)
	other := slots
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) { slots[i]++; other[i]++ })
	}
	s.InferLanes(0, 2)
}
func Conditional(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			slots[i]++
			if i == 0 {
				a.Step("first")
			}
		})
	}
	s.Lanes(0, slots)
}
func Reversed(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range 2 {
		j := 1 - i
		s.Go("worker", func(a *schedtest.Actor) { slots[j]++ })
	}
	s.Lanes(0, slots)
}
func Outside(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for i := range 2 {
		s.Go("worker", func(a *schedtest.Actor) { slots[i]++ })
	}
	s.Lanes(1, slots)
}

func Two(s *schedtest.Scenario) {
	values := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) { values[i]++; a.Step("count") })
	}
	s.Lanes(0, values)
}

func leak[T ~int](i T) int { return int(i) }

func Generic(s *schedtest.Scenario) {
	values := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { values[i] = leak(i) })
	}
	s.Lanes(0, values)
}

func Captured(s *schedtest.Scenario) {
	values := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			value := func() int { return int(i) }
			values[i] = value()
		})
	}
	s.Lanes(0, values)
}

func LateReader(s *schedtest.Scenario) {
	values := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { values[i]++ })
	}
	s.Lanes(0, values)
	s.Go("reader", func(a *schedtest.Actor) {
		if values[0] > 0 {
			a.Step("read")
		}
	})
}

func Partial(s *schedtest.Scenario) {
	values := make([]int, 3)[:2]
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { values[i]++ })
	}
	s.Lanes(0, values)
}

// Collect holds one contribution per worker across a pause.
// Each slot returns to zero once the total includes its value.
func Collect(s *schedtest.Scenario) {
	values := make([]int, 4)
	var sum int
	for i := range worker(4) {
		s.Go("worker", func(a *schedtest.Actor) {
			values[i] = a.Choose("value", 2)
			a.Step("add")
			sum += values[i]
			values[i] = 0
		})
	}
	s.Lanes(0, values)
}
