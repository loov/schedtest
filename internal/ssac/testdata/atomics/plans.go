package atomics

import (
	"sync/atomic"

	st "github.com/loov/schedtest"
)

// The reference plan starts with the same registration step as Compete.
// The comparison harness sets the initial count and checks the invariant.
type contest struct {
	total atomic.Int32
	flag  atomic.Bool
}

//schedtest:actor
func Attempt(a *st.Actor, w *contest) {
	a.Step("try")
	old := w.total.Load()
	won := w.total.CompareAndSwap(old, old+1)
	if won {
		w.flag.Store(true)
	}
}

//schedtest:scenario ContestPlan Attempt*2
