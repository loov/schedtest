package variants

import "github.com/loov/schedtest"

type pair struct{ A, B [1]int }
type pointer = *pair

func row(s *schedtest.Scenario, x pair) {
	s.Go("row", func(a *schedtest.Actor) {
		a.Choose("pick", x.A[0])
	})
}

func address(s *schedtest.Scenario, x pointer) {
	s.Go("address", func(a *schedtest.Actor) {
		a.Choose("pick", x.B[0])
	})
}

type option[T any] struct{ Count int }
type selected = option[int]

func generic(s *schedtest.Scenario, x selected) {
	s.Go("generic", func(a *schedtest.Actor) { a.Choose("pick", x.Count) })
}
