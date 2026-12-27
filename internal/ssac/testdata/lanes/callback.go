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
		return slots[i:end:end][0] + int(end)
	})
}

// CallbackCollect has the same scheduling points and contributions
// as Collect. The callback reads and clears a worker's saved value.
func CallbackCollect(s *st.Scenario) {
	collect(s, func(i worker, slots []int) int {
		v := slots[i]
		slots[i] = 0
		return v
	})
}

func collect(s *st.Scenario, take update) {
	values := make([]int, 4)
	var sum int
	for i := range worker(4) {
		s.Go("worker", func(a *st.Actor) {
			values[i] = a.Choose("value", 2)
			a.Step("add")
			sum += take(i, values)
		})
	}
	st.Lanes(s, 0, values)
}

// InferLanes requires direct indexing even if an explicit declaration
// could prove the same accesses safe after callback expansion.
func infer(s *st.Scenario, change update) {
	slots := make([]int, 2)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			slots[id] = change(id, slots)
		})
	}
	st.InferLanes(s, 0, 2)
}

func InferredCallback(s *st.Scenario) { infer(s, increment[worker]) }

// Omitting the maximum leaves a capacity that depends on the worker.
// The model refuses symmetry even when this caller only reads element zero.
func SliceOpen(s *st.Scenario) {
	register(s, func(i worker, slots []int) int {
		return slots[i : i+1][0] + 1
	})
}
