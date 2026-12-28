package indexmem

import st "github.com/loov/schedtest"

func bump[T ~int](p *T) { *p++ }
func Chosen(s *st.Scenario) {
	data := []int{0, 0}
	tail := data[1:]
	s.Go("left", func(a *st.Actor) {
		i := a.Choose("index", 2)
		bump(&data[i])
	})
	s.Go("right", func(*st.Actor) { tail[0]++ })
	s.Invariant(func() bool { return data[0]+data[1] <= 2 })
}
func Changed(s *st.Scenario) {
	var data [2]int
	var i int
	s.Go("left", func(*st.Actor) { bump(&data[i]) })
	s.Go("right", func(*st.Actor) { i = 1; data[0]++ })
	s.Invariant(func() bool { return data[0]+data[1] <= 2 })
}
