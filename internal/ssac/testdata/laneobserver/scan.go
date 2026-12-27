package laneobserver

import (
	"sync"

	st "github.com/loov/schedtest"
)

func VariableShift(s *st.Scenario) {
	observe(s, func(slots []int) int {
		x := 0
		for i, v := range slots {
			x |= v << (i - 1)
		}
		return x
	})
}

func VariableDivisor(s *st.Scenario) {
	observe(s, func(slots []int) int {
		x := 0
		for _, v := range slots {
			x += 1 / v
		}
		return x
	})
}

func readOther(left, right []int) int {
	x := 0
	for i := range left {
		x += right[i]
	}
	return x
}

func CrossColumn(s *st.Scenario) {
	left, right := make([]int, 2), make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			left[id] = 1
			right[id] = 2
		})
	}
	s.Go("reader", func(a *st.Actor) {
		a.Choose("seen", readOther(left, right)+1)
	})
	st.Lanes(s, 0, left)
	st.Lanes(s, 0, right)
}

func locked(mu *sync.Mutex, slots []int) int {
	x := 0
	for i, v := range slots {
		mu.Lock()
		x += i * v
		mu.Unlock()
	}
	return x
}

func LockInScan(s *st.Scenario) {
	var mu sync.Mutex
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) { a.Choose("seen", locked(&mu, slots)+1) })
	st.Lanes(s, 0, slots)
}

// All branches advance the same counter. Charging each back edge
// as a nested loop would reject even a single call on 64 rows.
func skip(slots []int) int {
	sum := 0
	for i, v := range slots {
		if v == 0 {
			continue
		}
		if i == 1 {
			continue
		}
		if v == 2 {
			continue
		}
		sum += v
	}
	return sum
}

func MultipleContinues(s *st.Scenario) {
	slots := make([]int, 64)
	for id := range worker(64) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) { a.Choose("seen", skip(slots)+1) })
	st.Lanes(s, 0, slots)
}

func ScanBudget(s *st.Scenario) {
	slots := make([]int, 16)
	for id := range worker(16) {
		s.Go("worker", func(*st.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *st.Actor) {
		n := 0
		for range 10000 {
			n += skip(slots)
		}
		a.Choose("seen", n+1)
	})
	st.Lanes(s, 0, slots)
}

// Before any worker runs the reader adds the first element, skips
// the second by position and the third by value. Running any worker
// before the scan also exercises the early continue for zero.
func ContinuePaths(s *st.Scenario) {
	slots := []int{1, 1, 2}
	for i := range worker(3) {
		s.Go("worker", func(*st.Actor) { slots[i] = 0 })
	}
	s.Go("reader", func(a *st.Actor) { a.Choose("seen", skip(slots)+1) })
	st.Lanes(s, 0, slots)
}
