package indexmem

import st "github.com/loov/schedtest"

func Scalar(s *st.Scenario, n int) {
	s.Go("left", func(*st.Actor) { bump(&n) })
	s.Go("right", func(*st.Actor) { n++ })
	s.Invariant(func() bool { return n <= 4 })
}

func Pair(s *st.Scenario, cells [2]int) {
	s.Go("left", func(*st.Actor) { bump(&cells[1]) })
	s.Go("right", func(*st.Actor) { cells[1]++ })
	s.Invariant(func() bool { return cells[1] <= cells[0] })
}

func Pointed(s *st.Scenario, n *int) {
	alias := n
	s.Go("left", func(*st.Actor) { bump(alias) })
	s.Go("right", func(*st.Actor) { *n++ })
	s.Invariant(func() bool { return *n <= 4 })
}

type Input struct {
	N     int
	Limit int
}

func (c *Input) increment() { c.N++ }
func Fields(s *st.Scenario, c *Input) {
	alias := c
	s.Go("left", func(*st.Actor) { alias.increment() })
	s.Go("right", func(*st.Actor) { c.N++ })
	s.Invariant(func() bool { return c.N <= c.Limit })
}

func FieldValue(s *st.Scenario, c Input) {
	s.Go("left", func(*st.Actor) { c.N++ })
	s.Go("right", func(*st.Actor) { bump(&c.N) })
	s.Invariant(func() bool { return c.N <= c.Limit })
}
