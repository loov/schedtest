package selectcase

import st "github.com/loov/schedtest"

func fill[T ~int8](s *st.Scenario, p *chan T) {
	for i := range 2 {
		*p <- T(-128 + i)
	}
	close(*p)
}

func Initial(s *st.Scenario) {
	ch := make(chan int8, 2)
	alias := &ch
	fill(s, alias)
	done := make(chan struct{}, 1)
	done <- struct{}{}
	s.Go("drain", func(*st.Actor) {
		if <-ch != -128 || <-ch != -127 {
			panic("fifo")
		}
		if _, ok := <-ch; ok {
			panic("open")
		}
		if _, ok := <-done; !ok {
			panic("closed")
		}
	})
}

func FullSetup(s *st.Scenario) {
	ch := make(chan bool, 1)
	for range 2 {
		ch <- true
	}
	s.Go("", func(*st.Actor) { <-ch })
}

func BlockedSetup(s *st.Scenario) {
	ch := make(chan int)
	s.Go("", func(*st.Actor) { <-ch })
	ch <- 1
}

func ClosedSetup(s *st.Scenario) {
	ch := make(chan int, 1)
	close(ch)
	ch <- 1
	s.Go("", func(*st.Actor) { <-ch })
}

func ClosedTwiceSetup(s *st.Scenario) {
	ch := make(chan int)
	close(ch)
	close(ch)
	s.Go("", func(*st.Actor) { <-ch })
}

func SendAfterSetup(s *st.Scenario) {
	ch := make(chan int, 1)
	s.Go("", func(*st.Actor) { ch <- 1 })
	close(ch)
}

func CloseAfterSetup(s *st.Scenario) {
	ch := make(chan int, 1)
	close(ch)
	s.Go("", func(*st.Actor) { defer close(ch) })
}
