package selectcase

import "github.com/loov/schedtest"

// Snapshot fails only if the sender parks first and the second case
// wins. Loading the operands again at transfer time hides the failure.
func Snapshot(s *schedtest.Scenario) {
	c := make(chan int)
	var input, got int
	s.Go("send", func(a *schedtest.Actor) {
		select {
		case c <- input:
		case c <- input + 1:
		}
	})
	s.Go("receive", func(a *schedtest.Actor) {
		input = 5
		got = <-c
	})
	s.Invariant(func() bool { return got != 1 })
}
