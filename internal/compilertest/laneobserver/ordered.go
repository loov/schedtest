package laneobserver

import "github.com/loov/schedtest"

func digits[T ~int](slots []T) T {
	var x T
	for _, v := range slots {
		x = 2*x + v
	}
	return x
}

// A worker can run after the scan but before the reader offers a choice.
// Actor one contributes the high bit and actor three the low bit.
func OrderedRead(s *schedtest.Scenario) {
	slots := make([]int, 3)
	s.Go("reader", func(a *schedtest.Actor) {
		alias := slots
		value := digits(alias)
		a.Step("pause")
		a.Choose("seen", value+1)
	})
	for id := range worker(3) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Lanes(1, slots)
}

func ChangedStride(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		x := 0
		for i := 0; i < len(slots); {
			x += slots[i]
			if x == 0 {
				i += 2
				continue
			}
			i++
		}
		return x
	})
}

func PastEnd(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		x := 0
		for i := 0; i < len(slots)+1; i++ {
			x += slots[i]
		}
		return x
	})
}

func PauseInsideScan(s *schedtest.Scenario) {
	slots := make([]int, 2)
	s.Go("reader", func(a *schedtest.Actor) {
		scan := func(vs []int) int {
			x := 0
			for i, v := range vs {
				if i == 1 {
					a.Step("middle")
				}
				x = 2*x + v
			}
			return x
		}
		a.Choose("seen", scan(slots)+1)
	})
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { slots[id] = 1 })
	}
	s.Lanes(1, slots)
}

func SavedAddress(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		var p *int
		for i := range slots {
			p = &slots[i]
		}
		return *p
	})
}

func WriteThroughAlias(s *schedtest.Scenario) {
	observe(s, func(slots []int) int {
		x := 0
		for i, v := range slots {
			x = 2*x + v
			p := &slots[i]
			*p = 0
		}
		return x
	})
}
