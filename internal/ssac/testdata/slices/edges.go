package slices

import st "github.com/loov/schedtest"

// Links keeps an interior pointer alive only through a shared array.
// Replacing one link must not redirect a pointer saved at the next step.
func Links(s *st.Scenario) {
	var links [2]*int
	var sum int
	s.Group("writer", 2, func(a *st.Actor) {
		n := a.Choose("slot", 2)
		var data [2]int
		data[1] = n + 1
		links[n] = &data[1]
		a.Step("load")
		p := links[n]
		a.Step("add")
		*p += 3
		sum += *links[n]
	})
	s.Invariant(func() bool { return sum <= 16 })
}

// Relay allocates the pointee before its two aliases. Only the slice
// header survives the first step, then only the loaded pointer survives.
func Relay(s *st.Scenario) {
	view := make([]*int, 1)
	var sum int
	s.Group("writer", 2, func(a *st.Actor) {
		n := a.Choose("value", 2) + 1
		p := new(int)
		*p = n
		row := make([]*int, 2)
		row[0] = p
		row[1] = row[0]
		view = row
		a.Step("load")
		q := view[1]
		a.Step("increment")
		*q++
		sum += *view[0]
	})
	s.Invariant(func() bool { return sum <= 8 })
}

// Deep holds a pointer to a pointer. The scalar is reachable through
// two links until the last array entry is cleared.
func Deep(s *st.Scenario) {
	var refs [2]**int
	var out int
	s.Go("owner", func(a *st.Actor) {
		p := new(int)
		*p = 7
		box := new(*int)
		*box = p
		refs[0] = box
		refs[1] = refs[0]
		a.Step("keep")
		**refs[0] += 4
		refs[0] = nil
		a.Step("load")
		out = **refs[1]
		refs[1] = nil
		a.Step("clear")
	})
	s.Invariant(func() bool { return out <= 11 })
}
