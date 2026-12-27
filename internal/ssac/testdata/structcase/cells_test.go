package structcase

import st "github.com/loov/schedtest"

func freshCell[T ~int](a *st.Actor, v T) *T {
	x := v
	a.Step("allocated")
	return &x
}

// The first result stays live while a second invocation of the same
// helper suspends. Writing through an alias must only affect the first.
func FreshCells(s *st.Scenario) {
	s.Go("caller", func(a *st.Actor) {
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
func CellPair(s *st.Scenario) {
	s.Go("caller", func(a *st.Actor) {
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
func PublishCell(s *st.Scenario) {
	seed := []int{0}
	current := &seed[0]
	s.Group("writer", 2, func(a *st.Actor) {
		p := freshCell(a, 7+a.Index())
		current = reveal(p)
		a.Step("published")
		if value := *current; value != 7 && value != 8 || *p != 7+a.Index() {
			panic("lost cell during publication")
		}
	})
}

func RepeatedCell(s *st.Scenario) {
	s.Go("caller", func(a *st.Actor) {
		for i := range 2 {
			*freshCell(a, i)++
		}
	})
}

func borrowCell[T ~int](a *st.Actor, p *T) *T {
	*p++
	a.Step("borrowed")
	return p
}

// Both closures borrow the same local. Calls nested in a closure
// and direct generic calls must all produce the same address.
func BorrowCell(s *st.Scenario) {
	s.Go("caller", func(a *st.Actor) {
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
func PublishBorrow(s *st.Scenario) {
	var sink [1]*int
	s.Go("caller", func(a *st.Actor) {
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

func NilBorrow(s *st.Scenario) {
	s.Go("caller", func(a *st.Actor) {
		x := 1
		*badResult(a, &x)++
	})
}
