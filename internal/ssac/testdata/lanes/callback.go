package lanes

import st "github.com/loov/schedtest"

type update = func(worker, []int) int

// Two calls of the same callback use different lane columns. Pause
// before checking the result so the selected value must survive.
func register(s *st.Scenario, change update) {
	x := make([]int, 2)
	y := []int{5, 5}
	for id := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			pick := a.Choose("column", 2)
			var n int
			if pick == 0 {
				n = change(id, x)
			} else {
				n = change(id, y)
			}
			a.Step("check")
			if n != 1+5*pick {
				panic("aliased columns")
			}
		})
	}
	st.Lanes(s, 0, x)
	st.Lanes(s, 0, y)
}

func increment[T ~int](i T, slots []int) int {
	n := slots[i] + 1
	slots[i] = n
	return n
}

func Callback(s *st.Scenario) { register(s, increment[worker]) }

func WrongColumn(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		slots[i]++
		return slots[0]
	})
}

func Expose(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		slots[i]++
		return int(uint8(i))
	})
}

func ViaPointer(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		p := &slots[i]
		return read(p)
	})
}

func read(p *int) int { return *p }

func IndexBranch(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		if int(i) == len(slots)-1 {
			return 1
		}
		return slots[i]
	})
}

func SliceCapacity(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		slots[i]++
		return cap(slots[i : i+1])
	})
}

func SliceEnd(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		return slots[i : i+1 : i+2][0]
	})
}

func SliceLeak(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		end := i + 1
		return slots[i:end][0] + int(end)
	})
}
