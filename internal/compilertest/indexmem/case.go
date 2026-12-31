package indexmem

import "github.com/loov/schedtest"

func Scalar(s *schedtest.Scenario, n int) {
	s.Go("left", func(*schedtest.Actor) { bump(&n) })
	s.Go("right", func(*schedtest.Actor) { n++ })
	s.Invariant(func() bool { return n <= 4 })
}

func Pair(s *schedtest.Scenario, cells [2]int) {
	s.Go("left", func(*schedtest.Actor) { bump(&cells[1]) })
	s.Go("right", func(*schedtest.Actor) { cells[1]++ })
	s.Invariant(func() bool { return cells[1] <= cells[0] })
}

func Pointed(s *schedtest.Scenario, n *int) {
	alias := n
	s.Go("left", func(*schedtest.Actor) { bump(alias) })
	s.Go("right", func(*schedtest.Actor) { *n++ })
	s.Invariant(func() bool { return *n <= 4 })
}

type Input struct {
	N     int
	Limit int
}

func (c *Input) increment() { c.N++ }
func Fields(s *schedtest.Scenario, c *Input) {
	alias := c
	s.Go("left", func(*schedtest.Actor) { alias.increment() })
	s.Go("right", func(*schedtest.Actor) { c.N++ })
	s.Invariant(func() bool { return c.N <= c.Limit })
}

func FieldValue(s *schedtest.Scenario, c Input) {
	s.Go("left", func(*schedtest.Actor) { c.N++ })
	s.Go("right", func(*schedtest.Actor) { bump(&c.N) })
	s.Invariant(func() bool { return c.N <= c.Limit })
}
