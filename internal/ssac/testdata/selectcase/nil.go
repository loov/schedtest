package selectcase

import st "github.com/loov/schedtest"

func Disabled(s *st.Scenario) {
	s.Go("poll", func(a *st.Actor) {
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

func DisabledPointer(s *st.Scenario) {
	s.Go("poll", func(*st.Actor) {
		var ch chan *int
		select {
		case <-ch:
		default:
		}
	})
}
