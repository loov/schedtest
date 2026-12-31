package lanes

import "github.com/loov/schedtest"

type pair[T any] struct {
	n   T
	set bool
}

// The first choice must survive the second. The step label exposes
// both the result and the polarity of the comparison in the graph.
func Compared(s *schedtest.Scenario) {
	rows := make([]pair[int], 2)
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			rows[id].set = true
			if (pair[int]{n: a.Choose("n", 2), set: a.Choose("set", 2) != 0}) != rows[id] {
				a.Step("different")
			} else {
				a.Step("equal")
			}
		})
	}
	s.Lanes(0, rows)
}

func ComparedLoop(s *schedtest.Scenario) {
	rows := make([]pair[int], 2)
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			r := &rows[id]
			for range 2 {
				if any(*r) == any(pair[int]{n: a.Choose("n", 2)}) {
					r.n++
				}
			}
		})
	}
	s.InferLanes(0, 2)
}

func Changed(s *schedtest.Scenario) {
	rows := make([]pair[int], 2)
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			old := rows[id]
			rows[id].n++
			if old == (pair[int]{n: a.Choose("n", 2)}) {
				a.Step("equal")
			}
		})
	}
	s.Lanes(0, rows)
}

func DifferentType(s *schedtest.Scenario) {
	type other pair[int]
	rows := make([]pair[int], 2)
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			if any(rows[id]) == any(other{n: a.Choose("n", 2)}) {
				a.Step("equal")
			}
		})
	}
	s.Lanes(0, rows)
}

func ReusedLiteral(s *schedtest.Scenario) {
	rows := make([]pair[int], 2)
	for id := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			x := pair[int]{n: a.Choose("n", 2)}
			if rows[id] == x {
				rows[id].n = x.n
			}
		})
	}
	s.Lanes(0, rows)
}

// A receiver can initiate the rendezvous or wake up with a delivery
// from the sender. Both routes must report the same source position.
func HandoffPanic(s *schedtest.Scenario) {
	rows := make([]pair[int], 2)
	in := make(chan int)
	for id := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			rows[id].n = 1
			if any(rows[id]) == any(pair[int]{n: <-in}) {
				panic("matched")
			}
		})
	}
	s.Go("feed", func(*schedtest.Actor) { in <- 1; in <- 2 })
	s.Lanes(0, rows)
}
