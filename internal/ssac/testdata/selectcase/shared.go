package selectcase

import (
	"sync/atomic"

	st "github.com/loov/schedtest"
)

func SharedClose(s *st.Scenario) {
	var closed bool
	ch := make(chan int)
	s.Go("close", func(*st.Actor) { close(ch) })
	s.Go("poll", func(*st.Actor) {
		select {
		case <-ch:
			closed = true
		default:
		}
	})
	s.Invariant(func() bool { return !closed || len(ch) == 0 })
}

func SharedSend(s *st.Scenario) {
	data := make(chan int)
	var value int
	s.Go("send", func(*st.Actor) { data <- 7 })
	s.Go("receive", func(*st.Actor) { value = <-data })
	s.Invariant(func() bool { return value == 0 || value == 7 })
}

func observe(s *st.Scenario, check func() bool, stop func()) {
	var quiet atomic.Bool
	started := make(chan int)
	s.Go("start", func(a *st.Actor) {
		ch := started
		if check() {
			close(ch)
			if quiet.Load() {
				a.Step("late")
			}
		}
	})
	s.Go("stop", func(*st.Actor) {
		stop()
		if !alreadyClosed(started) {
			quiet.Store(true)
		}
	})
}

func alreadyClosed(ch chan int) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func SharedCallbackClose(s *st.Scenario) {
	var stopped bool
	observe(s, func() bool { return !stopped }, func() { stopped = true })
}

func SharedCASClose(s *st.Scenario) {
	var stopped atomic.Bool
	observe(s, func() bool { return !stopped.CompareAndSwap(true, true) }, func() { stopped.Store(true) })
}

func SharedLengthClose(s *st.Scenario) {
	stopped := make(chan int, 1)
	observe(s, func() bool { return len(stopped) == 0 }, func() { stopped <- 1 })
}

func SharedDefaultClose(s *st.Scenario) {
	stopped := make(chan int)
	observe(s, func() bool { return !alreadyClosed(stopped) }, func() { close(stopped) })
}

// Capture the output before polling. A closed input permits an
// immediate close, while taking the default arm requires a new step.
func SharedSelectClose(s *st.Scenario) {
	in, out := make(chan int), make(chan int)
	s.Go("poll", func(*st.Actor) {
		dst := out
		alreadyClosed(in)
		close(dst)
	})
	s.Go("stop", func(*st.Actor) { close(in) })
}
