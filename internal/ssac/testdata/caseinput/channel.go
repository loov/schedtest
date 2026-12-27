package caseinput

import st "github.com/loov/schedtest"

// One input exercises an unbuffered handoff, a full buffer with a
// waiting sender and a buffer with space for both messages.
func Pipe(s *st.Scenario, x *input) {
	alias := x
	ch := make(chan int, alias.Count)
	alias.Count = 7
	s.Go("send", func(*st.Actor) {
		ch <- 1
		ch <- 2
	})
	s.Go("receive", func(*st.Actor) {
		first := <-ch
		second := <-ch
		x.Got = 10*first + second + cap(ch)
	})
}

func signal[T ~uint64](s *st.Scenario, n T) {
	ch := make(chan struct{}, n)
	s.Go("send", func(*st.Actor) { ch <- struct{}{} })
	s.Go("receive", func(*st.Actor) {
		<-ch
		if cap(ch) != int(n) || len(ch) != 0 {
			panic("wrong channel")
		}
	})
}

func Signals(s *st.Scenario, n uint64) {
	for i := range 2 {
		signal(s, n+uint64(i))
	}
}

func ChannelAlias(s *st.Scenario, n int) {
	ch := make(chan int, n)
	alias := ch
	s.Go("send", func(*st.Actor) { ch <- 1 })
	s.Go("receive", func(*st.Actor) { <-alias })
}
