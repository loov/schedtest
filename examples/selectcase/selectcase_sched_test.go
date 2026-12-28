// Package selectcase waits for a background job with select. The waiter
// takes the job's result or gives up when the job is cancelled,
// whichever channel is ready.
package selectcase

import "github.com/loov/schedtest"

// cancelled is what the waiter records when it gives up.
const cancelled = -1

// JobResult records one outcome from a select between job delivery and
// cancellation.
func JobResult(s *schedtest.Scenario) {
	results := make(chan int, 1)
	cancel := make(chan bool, 1)
	outcomes := make([]int, 0, 2)
	s.Go("worker", func(a *schedtest.Actor) { results <- 7 })
	s.Go("cancel", func(a *schedtest.Actor) { close(cancel) })
	s.Go("waiter", func(a *schedtest.Actor) {
		select {
		case result := <-results:
			outcomes = append(outcomes, result)
		case <-cancel:
			outcomes = append(outcomes, cancelled)
		}
	})
	// The waiter records exactly one outcome, never both.
	s.Invariant(func() bool { return len(outcomes) <= 1 })
	s.Predicate("one result", func() bool { return len(outcomes) == 1 && (outcomes[0] == 7 || outcomes[0] == cancelled) })
	s.Predicate("delivered", func() bool { return len(outcomes) == 1 && outcomes[0] == 7 })
	s.Predicate("cancelled", func() bool { return len(outcomes) == 1 && outcomes[0] == cancelled })
}

// QueuedResult starts the waiter first, so it can park in the select
// before the worker or the cancellation is ready.
func QueuedResult(s *schedtest.Scenario) {
	results := make(chan int, 1)
	cancel := make(chan bool, 1)
	var got, unread int
	s.Go("waiter", func(a *schedtest.Actor) {
		select {
		case result := <-results:
			got = result
		case <-cancel:
			got = cancelled
		}
	})
	s.Go("worker", func(a *schedtest.Actor) { results <- 7; unread = len(results) })
	s.Go("cancel", func(a *schedtest.Actor) { close(cancel) })
	// A delivered value leaves the buffer. Otherwise the buffer holds what
	// the worker saw after its send.
	s.Invariant(func() bool { return got != 7 || len(results) == 0 })
	s.Invariant(func() bool { return got == 7 || len(results) == unread })
	s.Predicate("handoff", func() bool { return got == 7 && unread == 0 })
	s.Predicate("buffered", func() bool { return got == 7 && unread == 1 })
	s.Predicate("cancelled", func() bool { return got == cancelled && unread == 1 })
}

// Stream sends three records through a one-slot buffer. The consumer
// must see them in order, then acknowledges so the producer can finish.
func Stream(s *schedtest.Scenario) {
	records := make(chan int, 1)
	ack := make(chan bool)
	var order int
	s.Go("producer", func(a *schedtest.Actor) { records <- 1; records <- 2; records <- 3; <-ack })
	s.Go("consumer", func(a *schedtest.Actor) {
		first := <-records
		second := <-records
		third := <-records
		order = first*100 + second*10 + third
		ack <- true
	})
	s.Invariant(func() bool { return order == 0 || order == 123 })
	s.Predicate("in order", func() bool { return order == 123 })
}
