package structcase

import "github.com/loov/schedtest"

func freshCell[T ~int](a *schedtest.Actor, v T) *T {
	x := v
	a.Step("allocated")
	return &x
}

// The first result stays live while a second invocation of the same
// helper suspends. Writing through an alias must only affect the first.
func FreshCells(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		v := a.Choose("value", 2)
		p := freshCell(a, v)
		q := freshCell(a, v)
		alias := reveal(p)
		a.Step("returned")
		*alias += 3
		if p == q || p != alias || *p != v+3 || *q != v {
			panic("wrong cell identity")
		}
	})
}

// A closure can select a different local at each return. Both results
// from that return must still identify the same cell after a pause.
func CellPair(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		pair := func() (*int, *int) {
			x := new(int)
			if a.Choose("cell", 2) == 0 {
				return x, x
			}
			y := 10
			return &y, &y
		}
		p, q := pair()
		pair() // Its effects remain even though neither result is used.
		v := *p
		a.Step("returned")
		*p++
		if *q != v+1 {
			panic("lost cell alias")
		}
	})
}

// A second actor can replace the shared pointer while the first still
// has a live result. Collection may move that result during either pause.
func PublishCell(s *schedtest.Scenario) {
	seed := []int{0}
	current := &seed[0]
	s.Group("writer", 2, func(a *schedtest.Actor) {
		p := freshCell(a, 7+a.Index())
		current = reveal(p)
		a.Step("published")
		if value := *current; value != 7 && value != 8 || *p != 7+a.Index() {
			panic("lost cell during publication")
		}
	})
}

func RepeatedCell(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		for i := range 2 {
			*freshCell(a, i)++
		}
	})
}

func borrowCell[T ~int](a *schedtest.Actor, p *T) *T {
	*p++
	a.Step("borrowed")
	return p
}

// Both closures borrow the same local. Calls nested in a closure
// and direct generic calls must all produce the same address.
func BorrowCell(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		initial := a.Choose("start", 2)
		x := initial
		get := func() *int { return &x }
		bump := func() *int { return borrowCell(a, &x) }
		p := get()
		q := bump()
		r := borrowCell(a, &x)
		a.Step("returned")
		*r += 3
		if p != q || q != r || *p != initial+5 || x != *p {
			panic("lost borrowed alias")
		}
	})
}

// Only the selected cell escapes into the shared pointer array.
func PublishBorrow(s *schedtest.Scenario) {
	var sink [1]*int
	s.Go("caller", func(a *schedtest.Actor) {
		x, y := 7, 2
		p, i := chooseElement(a, &x, &y)
		sink[0] = p
		a.Step("published")
		*sink[0]++
		if *p != 8-5*i || x != 8-i || y != 2+i {
			panic("wrong published alias")
		}
	})
}

func NilBorrow(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		x := 1
		*badResult(a, &x)++
	})
}

// A setup closure keeps the original scalar allocation as its binding.
// Publishing its address must not allocate a second cell for the result.
func SetupGetter(s *schedtest.Scenario) {
	n := 3
	registerGetter(s, &n, func(a *schedtest.Actor) *int { a.Step("borrow"); return &n })
}

func registerGetter(s *schedtest.Scenario, n *int, get func(*schedtest.Actor) *int) {
	var sink [1]*int
	s.Go("caller", func(a *schedtest.Actor) {
		p := get(a)
		sink[0] = p
		a.Step("published")
		*sink[0]++
		if *p != 4 || *n != 4 {
			panic("lost setup binding")
		}
	})
}

// A returned pointer can target a fixed setup field or an actor's
// local allocation. Save the selected backing and offset on each edge.
func MixedBorrow(s *schedtest.Scenario) {
	var sink [1]*int
	x := 7
	s.Go("caller", func(a *schedtest.Actor) {
		y := 2
		p, i := chooseElement(a, &x, &y)
		sink[0] = p
		a.Step("published")
		*sink[0]++
		if *p != 8-5*i || x != 8-i || y != 2+i {
			panic("wrong shared alias")
		}
	})
}

// A nil assignment clears one slot without changing the address
// in another. Dereferencing the cleared slot must fault before the
// shared-memory write can be offered.
func ClearSlot(s *schedtest.Scenario) {
	var slots [2]*int
	s.Go("caller", func(a *schedtest.Actor) {
		x := 4
		slots[0], slots[1] = &x, &x
		if a.Choose("clear", 2) != 0 {
			slots[1] = nil
		}
		a.Step("update")
		*slots[0]++
		*slots[1]++
		if x != 6 {
			panic("lost alias")
		}
	})
}
