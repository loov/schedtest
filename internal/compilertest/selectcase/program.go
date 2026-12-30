package selectcase

import (
	"sync/atomic"

	st "github.com/loov/schedtest"
)

// Pair has two possible transfers, initiated from either end. The
// receive result's tuple slot differs from its case number.
func Pair(s *st.Scenario) {
	small := make(chan int8)
	large := make(chan uint64)
	var negative int8
	var high uint64
	// Set read last so a check between shared writes sees a complete result.
	var read, valid bool
	s.Go("left", func(a *st.Actor) {
		select {
		case small <- -127:
		case v, ok := <-large:
			high, valid, read = v, ok, true
		}
	})
	s.Go("right", func(a *st.Actor) {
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
func Poll(s *st.Scenario) {
	data := make(chan int)
	cancel := make(chan bool)
	var sent, got int
	s.Go("offer", func(a *st.Actor) {
		select {
		case data <- 11:
			sent = 11
		case <-cancel:
			sent = -1
		case data <- 22:
			sent = 22
		}
	})
	s.Go("poll", func(a *st.Actor) {
		select {
		case v := <-data:
			got = v
		default:
			got = -1
		}
	})
	s.Go("cancel", func(a *st.Actor) { close(cancel) })
	s.Invariant(func() bool { return sent == 0 || got == 0 || sent == got })
}

func Closed(s *st.Scenario) {
	c := make(chan bool, 2)
	var v, ok bool
	s.Go("cancel", func(a *st.Actor) { close(c) })
	s.Go("read", func(a *st.Actor) { v, ok = <-c })
	s.Invariant(func() bool { return !v && !ok && len(c) == 0 && cap(c) == 2 })
}

func Stuck(s *st.Scenario) {
	c := make(chan int, 1)
	s.Go("send", func(a *st.Actor) { c <- 1; c <- 2 })
}

func Both(s *st.Scenario) {
	c := make(chan int)
	s.Go("send", func(a *st.Actor) {
		select {
		case c <- 1:
		default:
		}
	})
	s.Go("close", func(a *st.Actor) { close(c) })
}
func CloseFirst(s *st.Scenario) {
	c := make(chan int)
	s.Go("close", func(a *st.Actor) { close(c) })
	s.Go("send", func(a *st.Actor) { c <- 1 })
}
func Twice(s *st.Scenario) {
	c := make(chan bool)
	s.Group("close", 2, func(a *st.Actor) { close(c) })
}
func Later(s *st.Scenario) {
	c := make(chan bool)
	s.Go("close", func(a *st.Actor) { a.Step("before"); close(c) })
}
func Rebind(s *st.Scenario) {
	c := make(chan bool)
	other := make(chan bool)
	s.Go("change", func(a *st.Actor) { c = other })
	s.Go("read", func(a *st.Actor) { <-c })
}
func Alias(s *st.Scenario) {
	c := make(chan int)
	other := c
	s.Go("send", func(a *st.Actor) { c <- 1 })
	s.Go("read", func(a *st.Actor) { <-other })
}
func Missing(s *st.Scenario) {
	var c chan int
	s.Go("read", func(a *st.Actor) { <-c })
}
func Pointers(s *st.Scenario) {
	c := make(chan *int)
	s.Go("read", func(a *st.Actor) { <-c })
}
func UserPanic(s *st.Scenario) {
	c := make(chan int)
	d := make(chan int)
	s.Go("send", func(*st.Actor) { c <- 1 })
	s.Go("read", func(a *st.Actor) {
		select {
		case <-c:
			panic("failed")
		case <-d:
		}
	})
}

type signal = struct{}

func Signals(s *st.Scenario) {
	c := make(chan signal, 1)
	s.Go("send", func(*st.Actor) { c <- signal{}; c <- signal{}; close(c) })
	s.Go("read", func(*st.Actor) {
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

func Relay(s *st.Scenario) {
	c, d := make(chan struct{}), make(chan struct{})
	s.Go("send", func(*st.Actor) {
		select {
		case c <- struct{}{}:
		default:
			c <- struct{}{}
		}
	})
	s.Go("relay", func(*st.Actor) { relay(c, d) })
	s.Go("receive", func(*st.Actor) { <-d })
}

func MixedClose(s *st.Scenario) {
	c := make(chan signal)
	var x atomic.Int32
	s.Go("mixed", func(a *st.Actor) {
		if a.Index() == 0 {
			x.Load()
		}
		close(c)
	})
}

func LoopClose(s *st.Scenario) {
	c := make(chan signal)
	var x atomic.Int32
	s.Go("loop", func(*st.Actor) {
		for range 2 {
			x.Load()
			close(c)
		}
	})
}

func Records(s *st.Scenario) {
	c := make(chan struct{ n int })
	s.Go("receive", func(*st.Actor) { <-c })
}

func directional(s *st.Scenario, send chan<- int, recv <-chan int) {
	s.Go("send", func(*st.Actor) { send <- 9 })
	s.Go("receive", func(*st.Actor) {
		if <-recv != 9 {
			panic("wrong value")
		}
	})
}

func Directional(s *st.Scenario) {
	for range 2 {
		ch := make(chan int, 1)
		directional(s, ch, ch)
	}
}

func LateChannel(s *st.Scenario) {
	var recv <-chan int
	s.Go("receive", func(*st.Actor) {
		if <-recv != 3 {
			panic("wrong value")
		}
	})
	ch := make(chan int, 1)
	recv = ch
	ch <- 3
}

func ReboundAlias(s *st.Scenario) {
	ch := make(chan int)
	alias := ch
	s.Go("receive", func(*st.Actor) { <-alias })
	alias = make(chan int)
}

func AliasClose(s *st.Scenario) {
	ch := make(chan int)
	alias := ch
	s.Go("one", func(*st.Actor) { close(alias) })
	s.Go("two", func(*st.Actor) { close(ch) })
}

func readValue(ch chan int) int { return <-ch }

func HelperChannels(s *st.Scenario) {
	left, right := make(chan int, 1), make(chan int, 1)
	left <- 1
	right <- 2
	s.Go("left", func(*st.Actor) {
		if readValue(left) != 1 {
			panic("wrong left value")
		}
	})
	s.Go("right", func(*st.Actor) {
		if readValue(right) != 2 {
			panic("wrong right value")
		}
	})
}

func ChangingChannel(s *st.Scenario) {
	left, right := make(chan int, 1), make(chan int, 1)
	left <- 1
	right <- 2
	s.Go("both", func(*st.Actor) {
		if readValue(left)+readValue(right) != 3 {
			panic("wrong sum")
		}
	})
}
