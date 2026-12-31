package slices

import "github.com/loov/schedtest"

// Exchange registers the reader first. Its saved element may belong
// to either writer or the setup slice even after view is replaced.
func Exchange(s *schedtest.Scenario) {
	view := make([]int, 1)
	var sum int
	s.Go("reader", func(a *schedtest.Actor) {
		p := &view[0]
		a.Step("add")
		*p += 3
		sum += view[0]
	})
	s.Group("writer", 2, func(a *schedtest.Actor) {
		n := a.Choose("value", 2)
		row := make([]int, 1)
		row[0] = n + 1
		view = row
		a.Step("read")
		sum += row[0]
	})
	s.Invariant(func() bool { return sum <= 15 })
}

// Roles registers the same closure twice. The unnamed actor and the
// last registration have the same label but different continuations.
func Roles(s *schedtest.Scenario) {
	var count, extra int
	inc := func(a *schedtest.Actor) {
		before := count
		a.Step("commit")
		count = before + 1
	}
	s.Group("add", 2, inc)
	s.Go("", func(a *schedtest.Actor) { extra = a.Choose("pick", 2) + 2 })
	s.Go("actor2", inc)
	s.Invariant(func() bool { return count <= 3 })
	s.Invariant(func() bool { return extra <= 3 })
}

// Wide stores a private offset too large for a byte. A different
// actor has no private slots and reads a nil pointer from memory.
func Wide(s *schedtest.Scenario) {
	var roots [1]*int
	var out int
	s.Go("read", func(a *schedtest.Actor) { p := roots[0]; a.Step("save"); roots[0] = p })
	s.Go("write", func(a *schedtest.Actor) {
		data := make([]int, 257)
		data[256] = 9
		p := &data[256]
		a.Step("load")
		out = *p
	})
	s.Invariant(func() bool { return out <= 9 })
}

func BadSecond(s *schedtest.Scenario) {
	s.Go("first", func(a *schedtest.Actor) {})
	s.Go("second", func(a *schedtest.Actor) {
		n := a.Choose("cap", 2)
		buf := make([]int, n)
		a.Step("use")
		_ = buf[:]
	})
}
