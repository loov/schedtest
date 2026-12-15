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

//schedtest:queued
//schedtest:scenario
func Handoff(s *schedtest.Scenario) {
	data := make(chan int, 1)
	cancel := make(chan bool, 1)
	var received, waiting int
	s.Go("consumer", func(a *schedtest.Actor) {
		select {
		case x := <-data:
			received = x
		case <-cancel:
			received = -1
		}
	})
	s.Go("send", func(a *schedtest.Actor) { data <- 7; waiting = len(data) })
	s.Go("cancel", func(a *schedtest.Actor) { close(cancel) })
	s.Invariant(func() bool { return received != 7 || waiting <= 1 })
}

//schedtest:queued
//schedtest:scenario
func Pipeline(s *schedtest.Scenario) {
	data := make(chan int, 1)
	ack := make(chan bool)
	var sum int
	s.Go("writer", func(a *schedtest.Actor) { data <- 1; data <- 2; data <- 3; <-ack })
	s.Go("reader", func(a *schedtest.Actor) { x := <-data; y := <-data; z := <-data; sum = x*100 + y*10 + z; ack <- true })
	s.Invariant(func() bool { return sum == 0 || sum == 123 })
}
