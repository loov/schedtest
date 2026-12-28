package structcase

import (
	"sync"

	st "github.com/loov/schedtest"
)

func invokeThen[T any](f func(), result T) T {
	f()
	return result
}

// A panic in the callback must skip the caller's result and run the
// deferred unlock. A normal callback releases the same mutex before
// the caller resumes and attempts to take it again.
func CallbackPanic(s *st.Scenario) {
	var mu sync.Mutex
	var count int
	s.Go("caller", func(a *st.Actor) {
		if a.Choose("exit", 2) != 0 {
			f := func() {
				mu.Lock()
				defer mu.Unlock()
				count++
				a.Step("held")
				panic(count)
			}
			alias := f
			invokeThen(alias, false)
			panic("returned after panic")
		}
		ok := invokeThen(func() {
			mu.Lock()
			defer mu.Unlock()
			count++
			a.Step("held")
		}, true)
		if !ok || count != 1 || invokeThen(func() {}, false) {
			panic("bad callback result")
		}
		mu.Lock()
		mu.Unlock()
	})
}
