package mutex

import (
	"sync"

	st "github.com/loov/schedtest"
)

// schedgen takes actors over a named world for scenarios with a
// mutex. Use an initial Step for each actor's registration.
type total struct {
	mu sync.Mutex
	n  int
}

//schedtest:actor
func Count(a *st.Actor, w *total) {
	a.Step("inc")
	w.mu.Lock()
	n := w.n
	a.Step("update")
	w.n = n + 1
	w.mu.Unlock()
}

//schedtest:scenario CountPlan Count*3

//schedtest:actor
func Add(a *st.Actor, w *total) {
	a.Step("inc")
	w.mu.Lock()
	w.n++
	w.mu.Unlock()
}

//schedtest:actor
func CheckCount(a *st.Actor, w *total) {
	a.Step("check")
	want := a.Choose("count", 3)
	w.mu.Lock()
	if want == w.n {
		w.n = 0
	}
	w.mu.Unlock()
}

//schedtest:scenario ResetPlan Add*2 CheckCount
