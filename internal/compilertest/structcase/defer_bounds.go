package structcase

import "github.com/loov/schedtest"

func readSlot(a *schedtest.Actor, view []int, i int) (n int) {
	defer func() {
		n += a.Choose("delta", 2)
	}()
	return *unsafeSlot(a, view, i)
}

func deferredBounds(a *schedtest.Actor, data []int, i int) (n int) {
	defer func() {
		a.Step("finish")
		n *= 2
	}()
	return readSlot(a, data, i)
}

// The generic helper takes an address through a shortened view. An
// index inside its backing array can still fault. Both calls must unwind
// before reporting any fault, without publishing an adjusted result.
func DeferredBounds(s *schedtest.Scenario) {
	var result int
	data := []int{9, 8}
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("slot", 4) - 1
		if i == 2 {
			i = 1 << 30
		}
		result = deferredBounds(a, data[:1], i)
	})
	s.Invariant(func() bool { return result == 0 || result == 18 || result == 20 })
}
