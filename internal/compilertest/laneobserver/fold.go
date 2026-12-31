package laneobserver

import "github.com/loov/schedtest"

func countZero[T ~int](slots []T) int {
	n := 0
	for _, v := range slots {
		if v == 0 {
			n++
		}
	}
	return n
}

// The predicate and starting worker differ from the model's count.
func CountZero(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		alias := slots
		return countZero(alias)
	})
}

func FirstIndex(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		x := 0
		for i, v := range slots {
			if v == 1 {
				x = i
				break
			}
		}
		return x
	})
}

func CountRecords(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		n := 0
		for _, v := range slots {
			if v > n {
				n++
			}
		}
		return n
	})
}

func ByTwo(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		n := 0
		for _, v := range slots {
			if v == 1 {
				n += 2
			}
		}
		return n
	})
}

var seed, largest int

func OtherGlobal(s *schedtest.Scenario) {
	seed, largest = 0, 0
	observe(s, func(slots []int) int {
		largest = 0
		for _, v := range slots {
			largest = max(seed, v)
		}
		return largest
	})
}

// A worker can change the total between the two choices.
func RepeatedRange(s *schedtest.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		for range 2 {
			a.Choose("sum", total(slots)+1)
		}
	})
	s.Lanes(0, slots)
}

// The outer loop alone fits the budget. Counting every row on
// every iteration takes the reader over the limit before it pauses.
func RangeBudget(s *schedtest.Scenario) {
	slots := make([]int, 16)
	for id := range worker(16) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		n := 0
		for range 10000 {
			n += countZero(slots)
		}
		a.Choose("seen", n+1)
	})
	s.Lanes(0, slots)
}
