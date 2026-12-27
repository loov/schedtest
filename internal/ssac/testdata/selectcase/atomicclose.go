package selectcase

import (
	"sync/atomic"

	st "github.com/loov/schedtest"
)

// A poll can see the published flag before the channel closes. After
// observing the close it must also observe the preceding atomic store.
func AtomicClose(s *st.Scenario) {
	var flag atomic.Bool
	done := make(chan struct{})
	s.Go("finish", func(*st.Actor) {
		defer close(done)
		defer flag.Store(true)
	})
	s.Go("poll", func(a *st.Actor) {
		if flag.Load() {
			select {
			case <-done:
				a.Step("closed")
			default:
				a.Step("open")
			}
		}
		<-done
		if !flag.Load() {
			panic("closed before publishing")
		}
	})
}

// A store registered first runs after the close.
func ReverseClose(s *st.Scenario) {
	var flag atomic.Bool
	done := make(chan struct{})
	s.Go("finish", func(*st.Actor) {
		defer flag.Store(true)
		defer close(done)
	})
}

func OptionalStore(s *st.Scenario) {
	var flag atomic.Bool
	var publish bool
	done := make(chan struct{})
	s.Go("finish", func(*st.Actor) {
		defer close(done)
		if publish {
			flag.Store(true)
		}
	})
	s.Go("write", func(*st.Actor) { publish = true })
}
