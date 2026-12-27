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
