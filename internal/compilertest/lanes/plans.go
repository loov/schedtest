package lanes

import st "github.com/loov/schedtest"

type accumulator struct{ sum int }

// schedgen keeps each contribution in a frame until the actor
// returns. The first step stands for registration in Collect.
//
//schedtest:actor
func Contribute(a *st.Actor, w *accumulator) {
	a.Step("worker")
	value := a.Choose("value", 2)
	a.Step("add")
	w.sum += value
}

//schedtest:scenario CollectPlan Contribute*4

// Each worker in LockedCollect can always acquire its own lock.
// Keep that scheduling point in the reference plan.
//
//schedtest:actor
func LockedContribution(a *st.Actor, w *accumulator) {
	a.Step("worker")
	value := a.Choose("value", 2)
	a.Step("lock")
	w.sum += value
}

//schedtest:scenario LockedPlan LockedContribution*4
