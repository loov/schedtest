package laneobserver

import st "github.com/loov/schedtest"

type worker int

func Direct(s *st.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) {
		a.Choose("seen", slots[0]+1)
	})
	st.Lanes(s, 0, slots)
}

// The observer comes before the workers. Slot zero belongs to actor one.
func observe(s *st.Scenario, read func([]int) int) {
	slots := make([]int, 2)
	s.Go("reader", func(a *st.Actor) {
		a.Choose("seen", read(slots)+1)
	})
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	st.Lanes(s, 1, slots)
}

func Callback(s *st.Scenario) {
	observe(s, func(slots []int) int { return slots[0] })
}

func Write(s *st.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(*st.Actor) { slots[0]++ })
	st.Lanes(s, 0, slots)
}

func CallbackWrite(s *st.Scenario) {
	observe(s, func(slots []int) int {
		slots[0]++
		return slots[0]
	})
}

func change(p *int) int {
	*p++
	return *p
}

func Escape(s *st.Scenario) {
	observe(s, func(slots []int) int { return change(&slots[0]) })
}

func Dynamic(s *st.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) {
		i := a.Choose("slot", 2)
		a.Choose("seen", slots[i]+1)
	})
	st.Lanes(s, 0, slots)
}

func Rebind(s *st.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(*st.Actor) { slots = nil })
	st.Lanes(s, 0, slots)
}

func Inferred(s *st.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) { a.Choose("seen", slots[0]+1) })
	st.InferLanes(s, 0, 2)
}

func Alias(s *st.Scenario) {
	slots := make([]int, 2)
	alias := slots
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) { a.Choose("seen", alias[0]+1) })
	st.Lanes(s, 0, slots)
}

func at[T any](slots []T, i int) T { return slots[i] }

func Outside(s *st.Scenario) {
	observe(s, func(slots []int) int { return at(slots, 2) })
}
