package lanes

import "github.com/loov/schedtest"

// Buffer and receiver both start empty. A send can either enqueue
// or pick a receiver to finish on its next step.
func Receive(s *schedtest.Scenario) {
	values := make([]int, 2)
	in := make(chan int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { values[i] = <-in })
	}
	s.Go("feed", func(*schedtest.Actor) { in <- 1; in <- 2 })
	s.Lanes(0, values)
}

// Only the pending send distinguishes workers that have chosen
// different values. No contribution lives in the row at that gate.
func Send(s *schedtest.Scenario) {
	values := make([]int, 2)
	out := make(chan int, 1)
	var sum int
	for i := range worker(2) {
		s.Go("worker", func(a *schedtest.Actor) {
			out <- a.Choose("value", 2)
			values[i]++
		})
	}
	s.Go("drain", func(*schedtest.Actor) {
		sum += <-out
		sum += <-out
	})
	s.Invariant(func() bool { return sum <= 2 })
	s.InferLanes(0, 2)
}

func Rendezvous(s *schedtest.Scenario) {
	start := make(chan bool)
	s.Go("feed", func(*schedtest.Actor) { start <- true; start <- false })
	values := make([]bool, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) { values[i] = <-start })
	}
	s.Lanes(1, values)
}

func Select(s *schedtest.Scenario) {
	values := make([]int, 2)
	in := make(chan int)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			select {
			case v := <-in:
				values[i] = v
			case v := <-in:
				values[i] = -v
			}
		})
	}
	s.Go("feed", func(*schedtest.Actor) { in <- 1; in <- 2 })
	s.Lanes(0, values)
}

// Both workers get a zero. Only the comma-ok result tells a delivery
// from a receive on the closed channel.
func CloseAfterSend(s *schedtest.Scenario) {
	rows := make([]pair[int], 2)
	in := make(chan int, 1)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			rows[i].n, rows[i].set = <-in
		})
	}
	s.Go("feed", func(*schedtest.Actor) { in <- 0; close(in) })
	s.Lanes(0, rows)
}

func MultipleClosers(s *schedtest.Scenario) {
	values := make([]int, 2)
	out := make(chan int, 2)
	for i := range worker(2) {
		s.Go("worker", func(*schedtest.Actor) {
			out <- values[i]
			close(out)
		})
	}
	s.Lanes(0, values)
}
