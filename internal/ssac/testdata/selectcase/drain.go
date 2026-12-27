package selectcase

import st "github.com/loov/schedtest"

// Drain checks that close preserves the queue. The final receive
// distinguishes an empty closed channel from a delivered zero.
func Drain(s *st.Scenario) {
	c := make(chan int, 2)
	var first, second, third int
	var ok1, ok2, ok3, done bool
	s.Go("produce", func(a *st.Actor) { c <- 0; c <- 7; close(c) })
	s.Go("consume", func(a *st.Actor) {
		first, ok1 = <-c
		second, ok2 = <-c
		third, ok3 = <-c
		done = true
	})
	s.Invariant(func() bool { return !done || first == 0 && ok1 && second == 7 && ok2 && third == 0 && !ok3 })
}

func Deliver(s *st.Scenario) {
	c := make(chan int)
	var value int
	var ok, done bool
	s.Go("produce", func(a *st.Actor) { c <- 42; close(c) })
	s.Go("consume", func(a *st.Actor) { value = <-c; _, ok = <-c; done = true })
	s.Invariant(func() bool { return !done || value == 42 && !ok })
}
