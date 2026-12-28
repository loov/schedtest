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
