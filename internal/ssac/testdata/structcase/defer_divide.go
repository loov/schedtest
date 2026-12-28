package structcase

import st "github.com/loov/schedtest"

// Both operators can fail before the receive parks. The final pause
// must see the handoff even if there is no result to return.
func divideResult(a *st.Actor, in <-chan int, op, divisor int) (n int) {
	defer func() {
		a.Step("last")
		n *= 2
	}()
	defer func() {
		n += <-in
	}()

	if op&1 == 0 {
		return 10 / divisor
	}
	return 10 % divisor
}

func DeferredDivide(s *st.Scenario) {
	in := make(chan int)
	s.Go("caller", func(a *st.Actor) {
		op := a.Choose("operator", 4)
		divisor := -3 * (op / 2)
		got := divideResult(a, in, op, divisor)
		if op < 2 || op == 2 && got != 8 || op == 3 && got != 16 {
			panic("wrong deferred division result")
		}
	})
	s.Go("sender", func(*st.Actor) { in <- 7 })
}
