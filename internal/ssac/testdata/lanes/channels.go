package lanes

import st "github.com/loov/schedtest"

// Buffer and receiver both start empty. A send can either enqueue
// or pick a receiver to finish on its next step.
func Receive(s *st.Scenario) {
	values := make([]int, 2)
	in := make(chan int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { values[i] = <-in })
	}
	s.Go("feed", func(*st.Actor) { in <- 1; in <- 2 })
	st.Lanes(s, 0, values)
}

// Only the pending send distinguishes workers that have chosen
// different values. No contribution lives in the row at that gate.
func Send(s *st.Scenario) {
	values := make([]int, 2)
	out := make(chan int, 1)
	var sum int
	for i := range worker(2) {
		s.Go("worker", func(a *st.Actor) {
			out <- a.Choose("value", 2)
			values[i]++
		})
	}
	s.Go("drain", func(*st.Actor) {
		sum += <-out
		sum += <-out
	})
	s.Invariant(func() bool { return sum <= 2 })
	st.InferLanes(s, 0, 2)
}

func Rendezvous(s *st.Scenario) {
	start := make(chan bool)
	s.Go("feed", func(*st.Actor) { start <- true; start <- false })
	values := make([]bool, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) { values[i] = <-start })
	}
	st.Lanes(s, 1, values)
}

func Select(s *st.Scenario) {
	values := make([]int, 2)
	in := make(chan int)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			select {
			case v := <-in:
				values[i] = v
			case v := <-in:
				values[i] = -v
			}
		})
	}
	s.Go("feed", func(*st.Actor) { in <- 1; in <- 2 })
	st.Lanes(s, 0, values)
}

// Both workers get a zero. Only the comma-ok result tells a delivery
// from a receive on the closed channel.
func CloseAfterSend(s *st.Scenario) {
	rows := make([]entry, 2)
	in := make(chan int, 1)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			rows[i].n, rows[i].set = <-in
		})
	}
	s.Go("feed", func(*st.Actor) { in <- 0; close(in) })
	st.Lanes(s, 0, rows)
}

func MultipleClosers(s *st.Scenario) {
	values := make([]int, 2)
	out := make(chan int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*st.Actor) {
			out <- values[i]
			close(out)
		})
	}
	st.Lanes(s, 0, values)
}
