package structcase

import (
	"sync/atomic"

	st "github.com/loov/schedtest"
)

func discardPanic() { _ = recover() }

func recoverResult(a *st.Actor, data []int, i int) (n int) {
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
func RecoveredResult(s *st.Scenario) {
	var result int
	var done atomic.Int32
	data := []int{9, 6}
	s.Go("caller", func(a *st.Actor) {
		defer done.Store(1)
		defer discardPanic()
		result = recoverResult(a, data, a.Choose("exit", 4))
	})
	s.Invariant(func() bool { return result == 0 || result == 7 })
}
