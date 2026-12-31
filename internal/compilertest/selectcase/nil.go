package selectcase

import "github.com/loov/schedtest"

func Disabled(s *schedtest.Scenario) {
	s.Go("poll", func(a *schedtest.Actor) {
		var ch chan int
		select {
		case ch <- a.Choose("value", 2):
			panic("sent")
		case <-ch:
			panic("received")
		default:
		}
	})
}

func DisabledPointer(s *schedtest.Scenario) {
	s.Go("poll", func(*schedtest.Actor) {
		var ch chan *int
		select {
		case <-ch:
		default:
		}
	})
}
