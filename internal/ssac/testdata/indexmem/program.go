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

// A store through the old header must keep targeting the old array.
func Replace(s *st.Scenario) {
	old := []int{0, 0}
	current := old[1:]
	next := []int{0}
	s.Go("left", func(*st.Actor) { bump(&current[0]) })
	s.Go("right", func(*st.Actor) { current = next; old[1]++ })
	s.Invariant(func() bool { return old[1]+next[0] <= 2 })
}

func Shift(s *st.Scenario) {
	data := []int{0, 0}
	current := data
	s.Go("left", func(*st.Actor) { current[0]++ })
	s.Go("right", func(*st.Actor) { current = current[1:]; data[1]++ })
	s.Invariant(func() bool { return data[0]+data[1] <= 2 })
}
