package laneobserver

import (
	"sync"

	"github.com/loov/schedtest"
)

func VariableShift(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		x := 0
		for i, v := range slots {
			x |= v << (i - 1)
		}
		return x
	})
}

func VariableDivisor(s *schedtest.Scenario) {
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

func CrossColumn(s *schedtest.Scenario) {
	left, right := make([]int, 2), make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			left[id] = 1
			right[id] = 2
		})
	}
	s.Go("reader", func(a *schedtest.Actor) {
		a.Choose("seen", readOther(left, right)+1)
	})
	s.Lanes(0, left)
	s.Lanes(0, right)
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

func LockInScan(s *schedtest.Scenario) {
	var mu sync.Mutex
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *schedtest.Actor) { a.Choose("seen", locked(&mu, slots)+1) })
	s.Lanes(0, slots)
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

func MultipleContinues(s *schedtest.Scenario) {
	slots := make([]int, 64)
	for id := range worker(64) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *schedtest.Actor) { a.Choose("seen", skip(slots)+1) })
	s.Lanes(0, slots)
}

func ScanBudget(s *schedtest.Scenario) {
	slots := make([]int, 16)
	for id := range worker(16) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Go("reader", func(a *schedtest.Actor) {
		n := 0
		for range 10000 {
			n += skip(slots)
		}
		a.Choose("seen", n+1)
	})
	s.Lanes(0, slots)
}

// Before any worker runs the reader adds the first element, skips
// the second by position and the third by value. Running any worker
// before the scan also exercises the early continue for zero.
func ContinuePaths(s *schedtest.Scenario) {
	slots := []int{1, 1, 2}
	for i := range worker(3) {
		s.Go("worker", func(*schedtest.Actor) { slots[i] = 0 })
	}
	s.Go("reader", func(a *schedtest.Actor) { a.Choose("seen", skip(slots)+1) })
	s.Lanes(0, slots)
}
