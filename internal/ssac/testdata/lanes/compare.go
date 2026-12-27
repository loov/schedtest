package lanes

import st "github.com/loov/schedtest"

type pair[T any] struct {
	n   T
	set bool
}

type entry = pair[int]

// The first choice must survive the second. The step label exposes
// both the result and the polarity of the comparison in the graph.
func Compared(s *st.Scenario) {
	rows := make([]entry, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			rows[id].set = true
			if (entry{n: a.Choose("n", 2), set: a.Choose("set", 2) != 0}) != rows[id] {
				a.Step("different")
			} else {
				a.Step("equal")
			}
		})
	}
	st.Lanes(s, 0, rows)
}

func ComparedLoop(s *st.Scenario) {
	rows := make([]entry, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			r := &rows[id]
			for range 2 {
				if any(*r) == any(entry{n: a.Choose("n", 2)}) {
					r.n++
				}
			}
		})
	}
	st.InferLanes(s, 0, 2)
}

func Changed(s *st.Scenario) {
	rows := make([]entry, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			old := rows[id]
			rows[id].n++
			if old == (entry{n: a.Choose("n", 2)}) {
				a.Step("equal")
			}
		})
	}
	st.Lanes(s, 0, rows)
}

func DifferentType(s *st.Scenario) {
	type other entry
	rows := make([]entry, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			if any(rows[id]) == any(other{n: a.Choose("n", 2)}) {
				a.Step("equal")
			}
		})
	}
	st.Lanes(s, 0, rows)
}

func ReusedLiteral(s *st.Scenario) {
	rows := make([]entry, 2)
	for id := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			x := entry{n: a.Choose("n", 2)}
			if rows[id] == x {
				rows[id].n = x.n
			}
		})
	}
	st.Lanes(s, 0, rows)
}

// A receiver can initiate the rendezvous or wake up with a delivery
// from the sender. Both routes must report the same source position.
func HandoffPanic(s *st.Scenario) {
	rows := make([]entry, 2)
	in := make(chan int)
	for id := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			rows[id].n = 1
			if any(rows[id]) == any(entry{n: <-in}) {
				panic("matched")
			}
		})
	}
	s.Go("feed", func(*st.Actor) { in <- 1; in <- 2 })
	st.Lanes(s, 0, rows)
}
