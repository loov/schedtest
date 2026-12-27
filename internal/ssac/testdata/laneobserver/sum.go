package laneobserver

import st "github.com/loov/schedtest"

func Sum(s *st.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) {
		a.Choose("seen", slots[0]+slots[1]+1)
	})
	st.Lanes(s, 0, slots)
}

func SumThree(s *st.Scenario) {
	slots := make([]int, 3)
	for id := range worker(3) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) {
		a.Choose("seen", slots[0]+slots[1]+slots[2]+1)
	})
	st.Lanes(s, 0, slots)
}

func reverse(slots []int) int { return slots[1] + slots[0] }

func ReverseSum(s *st.Scenario) {
	observe(s, func(slots []int) int { return reverse(slots) })
}

func MixedSum(s *st.Scenario) {
	left, right := make([]int, 2), make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			left[id] = 1
			right[id] = 2
		})
	}
	s.Go("reader", func(a *st.Actor) {
		a.Choose("seen", left[0]+right[1]+1)
	})
	st.Lanes(s, 0, left)
	st.Lanes(s, 0, right)
}

func RepeatedSum(s *st.Scenario) {
	observe(s, func(slots []int) int { return slots[0] + slots[0] })
}

func PausedSum(s *st.Scenario) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) {
		first := slots[0]
		a.Step("pause")
		a.Choose("seen", first+slots[1]+1)
	})
	st.Lanes(s, 0, slots)
}

func ExtraSum(s *st.Scenario) {
	observe(s, func(slots []int) int {
		sum := slots[0] + slots[1]
		return sum + slots[0]
	})
}

func ReusedLoad(s *st.Scenario) {
	observe(s, func(slots []int) int {
		first := slots[0]
		sum := first + slots[1]
		return sum + first
	})
}

func total[T ~int](slots []T) T {
	var sum T
	for _, v := range slots {
		sum += v
	}
	return sum
}

func RangeSum(s *st.Scenario) {
	slots := make([]int, 3)
	for id := range worker(3) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) { a.Choose("seen", total(slots)+1) })
	st.Lanes(s, 0, slots)
}

func MutatingRange(s *st.Scenario) {
	observe(s, func(slots []int) int {
		sum := 0
		for i, v := range slots {
			sum += v
			slots[i] = 0
		}
		return sum
	})
}

func SkipRange(s *st.Scenario) {
	observe(s, func(slots []int) int {
		sum := 0
		for i, v := range slots {
			if i != 0 {
				sum += v
			}
		}
		return sum
	})
}

func ShiftedRange(s *st.Scenario) {
	observe(s, func(slots []int) int {
		sum := 0
		for i := range slots {
			sum += slots[i+1]
		}
		return sum
	})
}
