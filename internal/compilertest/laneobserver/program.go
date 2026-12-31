package laneobserver

import "github.com/loov/schedtest"

type worker int

func Direct(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		a.Choose("seen", slots[0]+1)
	})
	s.Lanes(0, slots)
}

// The observer comes before the workers. Slot zero belongs to actor one.
func observe(s *schedtest.Scenario, read func([]int) int) {
	slots := make([]int, 2)
	s.Go("reader", func(a *schedtest.Actor) {
		a.Choose("seen", read(slots)+1)
	})
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Lanes(1, slots)
}

func Callback(s *schedtest.Scenario) {
	observe(s, func(slots []int) int { return slots[0] })
}

func Write(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(*schedtest.Actor) { slots[0]++ })
	s.Lanes(0, slots)
}

func CallbackWrite(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		slots[0]++
		return slots[0]
	})
}

func change(p *int) int {
	*p++
	return *p
}

func Escape(s *schedtest.Scenario) {
	observe(s, func(slots []int) int { return change(&slots[0]) })
}

func Dynamic(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		i := a.Choose("slot", 2)
		a.Choose("seen", slots[i]+1)
	})
	s.Lanes(0, slots)
}

func Rebind(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(*schedtest.Actor) { slots = nil })
	s.Lanes(0, slots)
}

func Inferred(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *schedtest.Actor) { a.Choose("seen", slots[0]+1) })
	s.InferLanes(0, 2)
}

func Alias(s *schedtest.Scenario) {
	slots := make([]int, 2)
	alias := slots
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *schedtest.Actor) { a.Choose("seen", alias[0]+1) })
	s.Lanes(0, slots)
}

func at[T any](slots []T, i int) T { return slots[i] }

func Outside(s *schedtest.Scenario) {
	observe(s, func(slots []int) int { return at(slots, 2) })
}
