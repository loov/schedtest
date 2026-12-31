package variants

import st "github.com/loov/schedtest"

type rank int

func (rank) String() string { return "HOST" }

type narrow int8
type stable int
type genericRank[T any] int
type aliasRank = rank

func printRank(s *st.Scenario) {
	s.Go("print", func(a *st.Actor) { a.Fatal("host setup") })
}
