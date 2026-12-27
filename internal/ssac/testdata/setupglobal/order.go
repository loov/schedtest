package setupglobal

import st "github.com/loov/schedtest"

// go/ssa loads both operands before the receive. The Go compiler runs
// the receive first, when the writer has changed both operands.
func Delayed(s *st.Scenario) {
	total = 1
	local := 2
	done := make(chan int, 1)
	s.Go("read", func(a *st.Actor) {
		if got := total*100 + local*10 + <-done; got != 789 {
			a.Fatal(got)
		}
	})
	s.Go("write", func(*st.Actor) {
		total = 7
		local = 8
		done <- 9
	})
}

// The assignment ends the expression. Signal the writer only after
// saving the value so every schedule must use the earlier load.
func Saved(s *st.Scenario) {
	total = 1
	ready, done := make(chan int), make(chan int)
	s.Go("read", func(a *st.Actor) {
		before := total * 10
		ready <- 1
		if got := before + <-done; got != 12 {
			a.Fatal(got)
		}
	})
	s.Go("write", func(*st.Actor) {
		<-ready
		total = 7
		done <- 2
	})
}

func afterReceive[T ~int](p *T, done chan T) T {
	return *p*10 + <-done
}

func readTotal(done chan int) int {
	return afterReceive(&total, done)
}

func Nested(s *st.Scenario) {
	total = 1
	done := make(chan int)
	s.Go("read", func(a *st.Actor) {
		if got := readTotal(done); got != 72 {
			a.Fatal(got)
		}
	})
	s.Go("write", func(*st.Actor) {
		total = 7
		done <- 2
	})
}
