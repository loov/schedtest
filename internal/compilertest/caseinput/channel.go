package caseinput

import "github.com/loov/schedtest"

// One input exercises an unbuffered handoff, a full buffer with a
// waiting sender and a buffer with space for both messages.
func Pipe(s *schedtest.Scenario, x *input) {
	alias := x
	ch := make(chan int, alias.Count)
	alias.Count = 7
	s.Go("send", func(*schedtest.Actor) {
		ch <- 1
		ch <- 2
	})
	s.Go("receive", func(*schedtest.Actor) {
		first := <-ch
		second := <-ch
		x.Got = 10*first + second + cap(ch)
	})
}

func signal[T ~uint64](s *schedtest.Scenario, n T) {
	ch := make(chan struct{}, n)
	s.Go("send", func(*schedtest.Actor) { ch <- struct{}{} })
	s.Go("receive", func(*schedtest.Actor) {
		<-ch
		if cap(ch) != int(n) || len(ch) != 0 {
			panic("wrong channel")
		}
	})
}

func Signals(s *schedtest.Scenario, n uint64) {
	for i := range 2 {
		signal(s, n+uint64(i))
	}
}

func ChannelAlias(s *schedtest.Scenario, n int) {
	ch := make(chan int, n)
	alias := ch
	s.Go("send", func(*schedtest.Actor) { ch <- 1 })
	s.Go("receive", func(*schedtest.Actor) { <-alias })
}

// A receiver can arrive before the send, after it or after the
// deferred close. It must see the buffered value before the close.
func Drain(s *schedtest.Scenario, x *input) {
	ch := make(chan int, x.Count)
	s.Go("send", func(*schedtest.Actor) {
		defer close(ch)
		ch <- 12
	})
	s.Go("receive", func(*schedtest.Actor) {
		v, ok := <-ch
		_, more := <-ch
		if !ok || more {
			panic("wrong close order")
		}
		x.Got = v + cap(ch)
	})
}

// Prefilled snapshots both the capacity and the message before
// changing the input that supplied them.
func Prefilled(s *schedtest.Scenario, x *input) {
	ch := make(chan int, x.Count)
	ch <- x.Count
	x.Count = -1
	ch <- x.Count
	x.Next = len(ch) + cap(ch)
	close(ch)
	s.Go("drain", func(*schedtest.Actor) {
		if <-ch != cap(ch) || <-ch != -1 || x.Next != 2+cap(ch) {
			panic("setup changed")
		}
	})
}

// The same operations can rendezvous, hand off through a full buffer,
// or shift a queued value written by an earlier step.
func QueueHistory(s *schedtest.Scenario, n int) {
	ch := make(chan int, n)
	s.Go("producer", func(*schedtest.Actor) {
		ch <- 1
		ch <- 2
	})
	s.Go("consumer", func(*schedtest.Actor) {
		<-ch
		<-ch
	})
}
