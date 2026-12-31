package selectcase

import (
	"sync/atomic"

	"github.com/loov/schedtest"
)

// Pair has two possible transfers, initiated from either end. The
// receive result's tuple slot differs from its case number.
func Pair(s *schedtest.Scenario) {
	small := make(chan int8)
	large := make(chan uint64)
	var negative int8
	var high uint64
	// Set read last so a check between shared writes sees a complete result.
	var read, valid bool
	s.Go("left", func(a *schedtest.Actor) {
		select {
		case small <- -127:
		case v, ok := <-large:
			high, valid, read = v, ok, true
		}
	})
	s.Go("right", func(a *schedtest.Actor) {
		select {
		case large <- 1<<63 + 1:
		case v, ok := <-small:
			negative, valid, read = v, ok, true
		}
	})
	s.Invariant(func() bool {
		return !read || valid && (negative == -127 || high == 1<<63+1)
	})
}

// A default arm may win even with a peer if none of the channels
// is immediately ready. The two sends use the same channel.
func Poll(s *schedtest.Scenario) {
	data := make(chan int)
	cancel := make(chan bool)
	var sent, got int
	s.Go("offer", func(a *schedtest.Actor) {
		select {
		case data <- 11:
			sent = 11
		case <-cancel:
			sent = -1
		case data <- 22:
			sent = 22
		}
	})
	s.Go("poll", func(a *schedtest.Actor) {
		select {
		case v := <-data:
			got = v
		default:
			got = -1
		}
	})
	s.Go("cancel", func(a *schedtest.Actor) { close(cancel) })
	s.Invariant(func() bool { return sent == 0 || got == 0 || sent == got })
}

func Closed(s *schedtest.Scenario) {
	c := make(chan bool, 2)
	var v, ok bool
	s.Go("cancel", func(a *schedtest.Actor) { close(c) })
	s.Go("read", func(a *schedtest.Actor) { v, ok = <-c })
	s.Invariant(func() bool { return !v && !ok && len(c) == 0 && cap(c) == 2 })
}

func Stuck(s *schedtest.Scenario) {
	c := make(chan int, 1)
	s.Go("send", func(a *schedtest.Actor) { c <- 1; c <- 2 })
}

func Both(s *schedtest.Scenario) {
	c := make(chan int)
	s.Go("send", func(a *schedtest.Actor) {
		select {
		case c <- 1:
		default:
		}
	})
	s.Go("close", func(a *schedtest.Actor) { close(c) })
}
func CloseFirst(s *schedtest.Scenario) {
	c := make(chan int)
	s.Go("close", func(a *schedtest.Actor) { close(c) })
	s.Go("send", func(a *schedtest.Actor) { c <- 1 })
}
func Twice(s *schedtest.Scenario) {
	c := make(chan bool)
	s.Group("close", 2, func(a *schedtest.Actor) { close(c) })
}
func Later(s *schedtest.Scenario) {
	c := make(chan bool)
	s.Go("close", func(a *schedtest.Actor) { a.Step("before"); close(c) })
}
func Rebind(s *schedtest.Scenario) {
	c := make(chan bool)
	other := make(chan bool)
	s.Go("change", func(a *schedtest.Actor) { c = other })
	s.Go("read", func(a *schedtest.Actor) { <-c })
}
func Alias(s *schedtest.Scenario) {
	c := make(chan int)
	other := c
	s.Go("send", func(a *schedtest.Actor) { c <- 1 })
	s.Go("read", func(a *schedtest.Actor) { <-other })
}
func Missing(s *schedtest.Scenario) {
	var c chan int
	s.Go("read", func(a *schedtest.Actor) { <-c })
}
func Pointers(s *schedtest.Scenario) {
	c := make(chan *int)
	s.Go("read", func(a *schedtest.Actor) { <-c })
}
func UserPanic(s *schedtest.Scenario) {
	c := make(chan int)
	d := make(chan int)
	s.Go("send", func(*schedtest.Actor) { c <- 1 })
	s.Go("read", func(a *schedtest.Actor) {
		select {
		case <-c:
			panic("failed")
		case <-d:
		}
	})
}

type signal = struct{}

func Signals(s *schedtest.Scenario) {
	c := make(chan signal, 1)
	s.Go("send", func(*schedtest.Actor) { c <- signal{}; c <- signal{}; close(c) })
	s.Go("read", func(*schedtest.Actor) {
		_, ok := <-c
		if !ok {
			panic("early close")
		}
		select {
		case _, ok = <-c:
			if !ok {
				panic("lost signal")
			}
		}
		if _, ok := <-c; ok || len(c) != 0 || cap(c) != 1 {
			panic("open")
		}
	})
}

func relay[T any](c <-chan T, d chan<- T) { d <- <-c }

func Relay(s *schedtest.Scenario) {
	c, d := make(chan struct{}), make(chan struct{})
	s.Go("send", func(*schedtest.Actor) {
		select {
		case c <- struct{}{}:
		default:
			c <- struct{}{}
		}
	})
	s.Go("relay", func(*schedtest.Actor) { relay(c, d) })
	s.Go("receive", func(*schedtest.Actor) { <-d })
}

func MixedClose(s *schedtest.Scenario) {
	c := make(chan signal)
	var x atomic.Int32
	s.Go("mixed", func(a *schedtest.Actor) {
		if a.Index() == 0 {
			x.Load()
		}
		close(c)
	})
}

func LoopClose(s *schedtest.Scenario) {
	c := make(chan signal)
	var x atomic.Int32
	s.Go("loop", func(*schedtest.Actor) {
		for range 2 {
			x.Load()
			close(c)
		}
	})
}

func Records(s *schedtest.Scenario) {
	c := make(chan struct{ n int })
	s.Go("receive", func(*schedtest.Actor) { <-c })
}

func directional(s *schedtest.Scenario, send chan<- int, recv <-chan int) {
	s.Go("send", func(*schedtest.Actor) { send <- 9 })
	s.Go("receive", func(*schedtest.Actor) {
		if <-recv != 9 {
			panic("wrong value")
		}
	})
}

func Directional(s *schedtest.Scenario) {
	for range 2 {
		ch := make(chan int, 1)
		directional(s, ch, ch)
	}
}

func LateChannel(s *schedtest.Scenario) {
	var recv <-chan int
	s.Go("receive", func(*schedtest.Actor) {
		if <-recv != 3 {
			panic("wrong value")
		}
	})
	ch := make(chan int, 1)
	recv = ch
	ch <- 3
}

func ReboundAlias(s *schedtest.Scenario) {
	ch := make(chan int)
	alias := ch
	s.Go("receive", func(*schedtest.Actor) { <-alias })
	alias = make(chan int)
}

func AliasClose(s *schedtest.Scenario) {
	ch := make(chan int)
	alias := ch
	s.Go("one", func(*schedtest.Actor) { close(alias) })
	s.Go("two", func(*schedtest.Actor) { close(ch) })
}

func readValue(ch chan int) int { return <-ch }

func HelperChannels(s *schedtest.Scenario) {
	left, right := make(chan int, 1), make(chan int, 1)
	left <- 1
	right <- 2
	s.Go("left", func(*schedtest.Actor) {
		if readValue(left) != 1 {
			panic("wrong left value")
		}
	})
	s.Go("right", func(*schedtest.Actor) {
		if readValue(right) != 2 {
			panic("wrong right value")
		}
	})
}

func ChangingChannel(s *schedtest.Scenario) {
	left, right := make(chan int, 1), make(chan int, 1)
	left <- 1
	right <- 2
	s.Go("both", func(*schedtest.Actor) {
		if readValue(left)+readValue(right) != 3 {
			panic("wrong sum")
		}
	})
}
