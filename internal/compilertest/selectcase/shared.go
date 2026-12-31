package selectcase

import (
	"sync/atomic"

	"github.com/loov/schedtest"
)

func SharedClose(s *schedtest.Scenario) {
	var closed bool
	ch := make(chan int)
	s.Go("close", func(*schedtest.Actor) { close(ch) })
	s.Go("poll", func(*schedtest.Actor) {
		select {
		case <-ch:
			closed = true
		default:
		}
	})
	s.Invariant(func() bool { return !closed || len(ch) == 0 })
}

func SharedSend(s *schedtest.Scenario) {
	data := make(chan int)
	var value int
	s.Go("send", func(*schedtest.Actor) { data <- 7 })
	s.Go("receive", func(*schedtest.Actor) { value = <-data })
	s.Invariant(func() bool { return value == 0 || value == 7 })
}

func observe(s *schedtest.Scenario, check func() bool, stop func()) {
	var quiet atomic.Bool
	started := make(chan int)
	s.Go("start", func(a *schedtest.Actor) {
		ch := started
		if check() {
			close(ch)
			if quiet.Load() {
				a.Step("late")
			}
		}
	})
	s.Go("stop", func(*schedtest.Actor) {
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

func SharedCallbackClose(s *schedtest.Scenario) {
	var stopped bool
	observe(s, func() bool { return !stopped }, func() { stopped = true })
}

func SharedCASClose(s *schedtest.Scenario) {
	var stopped atomic.Bool
	observe(s, func() bool { return !stopped.CompareAndSwap(true, true) }, func() { stopped.Store(true) })
}

func SharedLengthClose(s *schedtest.Scenario) {
	stopped := make(chan int, 1)
	observe(s, func() bool { return len(stopped) == 0 }, func() { stopped <- 1 })
}

func SharedDefaultClose(s *schedtest.Scenario) {
	stopped := make(chan int)
	observe(s, func() bool { return !alreadyClosed(stopped) }, func() { close(stopped) })
}

// Capture the output before polling. A closed input permits an
// immediate close, while taking the default arm requires a new step.
func SharedSelectClose(s *schedtest.Scenario) {
	in, out := make(chan int), make(chan int)
	s.Go("poll", func(*schedtest.Actor) {
		dst := out
		alreadyClosed(in)
		close(dst)
	})
	s.Go("stop", func(*schedtest.Actor) { close(in) })
}
