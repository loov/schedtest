package structcase

import (
	"sync/atomic"

	"github.com/loov/schedtest"
)

func discardPanic() { _ = recover() }

func recoverResult(a *schedtest.Actor, data []int, i int) (n int) {
	defer func() {
		a.Step("last")
		n++
	}()
	if i == 0 {
		panic("zero")
	}
	return data[i-1] / (i - 1)
}

// The helper must finish its defer before the actor recovers. The
// earlier store runs on every exit. Only one choice publishes n.
func RecoveredResult(s *schedtest.Scenario) {
	var result int
	var done atomic.Int32
	data := []int{9, 6}
	s.Go("caller", func(a *schedtest.Actor) {
		defer done.Store(1)
		defer discardPanic()
		result = recoverResult(a, data, a.Choose("exit", 4))
	})
	s.Invariant(func() bool { return result == 0 || result == 7 })
}

// An index into the same view can fail before or after registration.
// On the second trip the fault also has to bypass the loop back edge.
func RecoveryLoop(s *schedtest.Scenario) {
	data := []int{9, 6}
	s.Go("caller", func(a *schedtest.Actor) {
		offset := a.Choose("offset", 3)
		sum := data[offset]
		defer discardPanic()
		for i := range 2 {
			sum += data[offset+i]
			a.Step("loop")
		}
		if sum == 24 {
			a.Step("complete")
		}
	})
}
