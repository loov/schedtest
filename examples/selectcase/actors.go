// Package selectcase explores a race between delivery and cancellation.
package selectcase

import "github.com/loov/schedtest"

//go:generate go run ../../cmd/schedgen -in . -out frames.go

//schedtest:scenario
func Delivery(s *schedtest.Scenario) {
	data := make(chan int, 1)
	cancel := make(chan bool, 1)
	history := make([]int, 0, 2)
	s.Go("sender", func(a *schedtest.Actor) { data <- 7 })
	s.Go("cancel", func(a *schedtest.Actor) { close(cancel) })
	s.Go("consumer", func(a *schedtest.Actor) {
		select {
		case value := <-data:
			history = append(history, value)
		case <-cancel:
			history = append(history, -1)
		}
	})
	s.Invariant(func() bool { return len(history) <= 1 })
}
