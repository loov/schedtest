// Package channel checks a handoff between a producer and a consumer.
package channel

import (
	"testing"

	"github.com/loov/schedtest"
)

// TestDelivery checks that the consumer gets one value before the channel
// closes, whichever actor starts first.
func TestDelivery(t *testing.T) {
	setup := func(s *schedtest.Scenario) {
		jobs := make(chan int)
		s.Go("producer", func(*schedtest.Actor) {
			jobs <- 42
			close(jobs)
		})
		s.Go("consumer", func(a *schedtest.Actor) {
			if job, ok := <-jobs; !ok || job != 42 {
				a.Fatal("expected job 42")
			}
			if _, ok := <-jobs; ok {
				a.Fatal("expected the channel to close")
			}
		})
	}
	schedtest.RunTest(t, func(t *testing.T) {
		schedtest.Check(t, setup, schedtest.Options{})
	})
}
