package variants

import st "github.com/loov/schedtest"

type pair struct{ A, B [1]int }
type pointer = *pair

func row(s *st.Scenario, x pair) {
	s.Go("row", func(a *st.Actor) {
		a.Choose("pick", x.A[0])
	})
}

func address(s *st.Scenario, x pointer) {
	s.Go("address", func(a *st.Actor) {
		a.Choose("pick", x.B[0])
	})
}

type option[T any] struct{ Count int }
type selected = option[int]

func generic(s *st.Scenario, x selected) {
	s.Go("generic", func(a *st.Actor) { a.Choose("pick", x.Count) })
}
