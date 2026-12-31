package setupglobal

import "github.com/loov/schedtest"

// go/ssa loads both operands before the receive. The Go compiler runs
// the receive first, when the writer has changed both operands.
func Delayed(s *schedtest.Scenario) {
	total = 1
	local := 2
	done := make(chan int, 1)
	s.Go("read", func(a *schedtest.Actor) {
		if got := total*100 + local*10 + <-done; got != 789 {
			a.Fatal(got)
		}
	})
	s.Go("write", func(*schedtest.Actor) {
		total = 7
		local = 8
		done <- 9
	})
}

// The assignment ends the expression. Signal the writer only after
// saving the value so every schedule must use the earlier load.
func Saved(s *schedtest.Scenario) {
	total = 1
	ready, done := make(chan int), make(chan int)
	s.Go("read", func(a *schedtest.Actor) {
		before := total * 10
		ready <- 1
		if got := before + <-done; got != 12 {
			a.Fatal(got)
		}
	})
	s.Go("write", func(*schedtest.Actor) {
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

func Nested(s *schedtest.Scenario) {
	total = 1
	done := make(chan int)
	s.Go("read", func(a *schedtest.Actor) {
		if got := readTotal(done); got != 72 {
			a.Fatal(got)
		}
	})
	s.Go("write", func(*schedtest.Actor) {
		total = 7
		done <- 2
	})
}

func changeTotal() int {
	total = 7
	return total
}

// Reading the left side waits for both paths through the condition.
// The short circuit leaves total alone on one of them.
func equalAfter(a *schedtest.Actor) bool {
	return (total == 7) == (a.Choose("pick", 2) == 1 && changeTotal() == 7)
}

func Joined(s *schedtest.Scenario) {
	total = 1
	s.Go("reader", func(a *schedtest.Actor) {
		if !equalAfter(a) {
			a.Fatal("wrong operand order")
		}
	})
}

type record struct{ value int }

// The stationary worker record does not prove that the other operand,
// which reads a mutable variable of the package, stays unchanged.
func EarlyCopy(s *schedtest.Scenario) {
	total = 1
	slots := make([]record, 2)
	for i := range 2 {
		s.Go("worker", func(a *schedtest.Actor) {
			slots[i].value = 1
			if (any(record{total}) == any(slots[i])) == (changeTotal() == 7) {
				a.Step("same")
			}
		})
	}
	s.Lanes(0, slots)
}
