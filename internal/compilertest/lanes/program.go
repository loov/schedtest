package lanes

import st "github.com/loov/schedtest"

type worker int
type alias = worker

// Marks, values and a saved local must stay with their worker when
// the key swaps two rows. A value of zero alone cannot identify a row.
func Pairs(s *st.Scenario) {
	marks := make([]bool, 2)
	values := make([]int, 2)
	for i := range alias(2) {
		s.Go("worker", func(a *st.Actor) {
			v := a.Choose("value", 2)
			marks[i] = a.Choose("mark", 2) == 1
			a.Step("apply")
			values[i] = v
		})
	}
	st.Lanes(s, 0, marks)
	st.Lanes(s, 0, values)
}

// Workers zero and two start alike. Once the middle worker overwrites
// its initial value, it can also match another worker.
func Shapes(s *st.Scenario) {
	data := []int{0, 1, 0}
	for i := range worker(3) {
		s.Go("work", func(a *st.Actor) {
			data[i] = a.Choose("value", 2)
		})
	}
	st.Lanes(s, 0, data)
}

func Offset(s *st.Scenario) {
	var total int
	s.Go("first", func(a *st.Actor) { total++ })
	data := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) { data[i] = total; a.Step("read"); total += data[i] })
	}
	s.Invariant(func() bool { return total <= 4 })
	st.Lanes(s, 1, data)
}

func Group(s *st.Scenario) {
	data := make([]int, 3)
	s.Group("work", 3, func(a *st.Actor) { data[a.Index()]++; a.Step("observe") })
	st.Lanes(s, 0, data)
}

func Other(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("other", func(a *st.Actor) { slots[1-i]++ })
	}
	st.Lanes(s, 0, slots)
}
func Observer(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) { slots[i]++ })
	}
	s.Go("reader", func(a *st.Actor) {
		if slots[0] == 1 {
			panic("read")
		}
	})
	st.Lanes(s, 0, slots)
}
func Check(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) { slots[i]++ })
	}
	s.Invariant(func() bool { return slots[0] == 0 })
	st.Lanes(s, 0, slots)
}
func Mutable(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) { slots[i]++; i++ })
	}
	st.Lanes(s, 0, slots)
}
func Rebind(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) { slots[i]++; slots = make([]int, 2) })
	}
	st.Lanes(s, 0, slots)
}
func escape(i worker) int { return int(i) }
func Escaping(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) { slots[i] = escape(i) })
	}
	st.Lanes(s, 0, slots)
}
func Pointer(s *st.Scenario) {
	slots := make([]int, 2)
	var p *int
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) { p = &slots[i]; *p++ })
	}
	st.Lanes(s, 0, slots)
}
func Alias(s *st.Scenario) {
	slots := make([]int, 2)
	other := slots
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) { slots[i]++; other[i]++ })
	}
	st.InferLanes(s, 0, 2)
}
func Conditional(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			slots[i]++
			if i == 0 {
				a.Step("first")
			}
		})
	}
	st.Lanes(s, 0, slots)
}
func Reversed(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range 2 {
		j := 1 - i
		s.Go("worker", func(a *st.Actor) { slots[j]++ })
	}
	st.Lanes(s, 0, slots)
}
func Outside(s *st.Scenario) {
	slots := make([]int, 2)
	for i := range 2 {
		s.Go("worker", func(a *st.Actor) { slots[i]++ })
	}
	st.Lanes(s, 1, slots)
}

func Two(s *st.Scenario) {
	values := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) { values[i]++; a.Step("count") })
	}
	st.Lanes(s, 0, values)
}

func leak[T ~int](i T) int { return int(i) }

func Generic(s *st.Scenario) {
	values := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { values[i] = leak(i) })
	}
	st.Lanes(s, 0, values)
}

func Captured(s *st.Scenario) {
	values := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			value := func() int { return int(i) }
			values[i] = value()
		})
	}
	st.Lanes(s, 0, values)
}

func LateReader(s *st.Scenario) {
	values := make([]int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { values[i]++ })
	}
	st.Lanes(s, 0, values)
	s.Go("reader", func(a *st.Actor) {
		if values[0] > 0 {
			a.Step("read")
		}
	})
}

func Partial(s *st.Scenario) {
	values := make([]int, 3)[:2]
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { values[i]++ })
	}
	st.Lanes(s, 0, values)
}

// Collect holds one contribution per worker across a pause.
// Each slot returns to zero once the total includes its value.
func Collect(s *st.Scenario) {
	values := make([]int, 4)
	var sum int
	for i := range worker(4) {
		s.Go("worker", func(a *st.Actor) {
			values[i] = a.Choose("value", 2)
			a.Step("add")
			sum += values[i]
			values[i] = 0
		})
	}
	st.Lanes(s, 0, values)
}
