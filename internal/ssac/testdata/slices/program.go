// Package slices exercises typed snapshots with a runtime choice of backing array.
package slices

import st "github.com/loov/schedtest"

// Grow retains a pointer across append. Each actor chooses whether to
// share the appended element with other actors or use private storage.
func Grow(s *st.Scenario) {
	var cells [3]int
	s.Group("writer", 2, func(a *st.Actor) {
		spare := a.Choose("capacity", 2)
		window := cells[1 : 2 : 2+spare]
		p := &window[0]
		a.Step("grow")
		buf := append(window, *p+1)
		a.Step("write")
		buf[0] += buf[1]
		*p += buf[0]
		cells[0] += len(buf)
	})
	s.Invariant(func() bool { return cells[0] <= 4 })
}
