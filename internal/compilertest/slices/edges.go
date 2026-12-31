package slices

import "github.com/loov/schedtest"

// Links keeps an interior pointer alive only through a shared array.
// Replacing one link must not redirect a pointer saved at the next step.
func Links(s *schedtest.Scenario) {
	var links [2]*int
	var sum int
	s.Group("writer", 2, func(a *schedtest.Actor) {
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
func Relay(s *schedtest.Scenario) {
	view := make([]*int, 1)
	var sum int
	s.Group("writer", 2, func(a *schedtest.Actor) {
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
func Deep(s *schedtest.Scenario) {
	var refs [2]**int
	var out int
	s.Go("owner", func(a *schedtest.Actor) {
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

// Setup stores addresses of a captured scalar and an array element.
// The first field is also a valid address, distinct from a nil entry.
func Setup(s *schedtest.Scenario) {
	var count int
	var data [2]int
	var table [3]*int
	table[0] = &count
	table[1] = &data[1]
	var wasNil [1]bool
	s.Go("writer", func(a *schedtest.Actor) {
		p := table[0]
		q := table[2]
		table[2] = &count
		a.Step("write")
		wasNil[0] = q == nil
		*p += 2
		*table[1] = *table[2] + 1
		table[0] = q
	})
	s.Invariant(func() bool { return *table[1] <= 3 })
}

// Bulk holds the only pointer to the scalar beyond the slice length.
// Reslicing, overlapping copy and append must preserve the address.
func Bulk(s *schedtest.Scenario) {
	var tmp [1]*int
	view := make([]*int, 1)
	var out int
	s.Go("owner", func(a *schedtest.Actor) {
		p := new(int)
		*p = 9
		tmp[0] = p
		row := make([]*int, 3)
		row[2] = tmp[0]
		tmp[0] = nil
		view = row[:1]
		a.Step("extend")
		v := view[:cap(view)]
		copy(v, v[1:])
		view = append(v, v[1])
		a.Step("alias")
		*view[1] += 3
		out = *view[2] + *view[3]
		// Drop the entire row without clearing its elements. Scanning
		// the scalar site first would keep a dead target alive.
		view = tmp[:]
		a.Step("empty")
	})
	s.Invariant(func() bool { return out <= 24 })
}

func DynamicLinks(s *schedtest.Scenario) {
	view := make([]*int, 1)
	s.Go("owner", func(a *schedtest.Actor) {
		n := a.Choose("capacity", 2) + 1
		view = make([]*int, n)
	})
	s.Invariant(func() bool { return len(view) > 0 })
}

// A check cannot borrow the initial target after an actor clears the slot.
func ClearObservedSlot(s *schedtest.Scenario) {
	var count int
	table := [1]*int{&count}
	s.Go("clear", func(*schedtest.Actor) { table[0] = nil })
	s.Invariant(func() bool { return *table[0] == 0 })
}

// Dropping a row must merge the two paths even though the row holds a
// different pointer target beyond its length on each path.
func ForgetLinks(s *schedtest.Scenario) {
	var empty [1]*int
	var out int
	view := make([]*int, 1)
	s.Go("owner", func(a *schedtest.Actor) {
		p := new(int)
		*p = a.Choose("value", 2)
		row := make([]*int, 2)
		row[1] = p
		view = row[:1]
		a.Step("keep")
		out = *view[:2][1]
		out = 0
		view = empty[:]
		a.Step("empty")
	})
	s.Invariant(func() bool { return out <= 1 })
}
