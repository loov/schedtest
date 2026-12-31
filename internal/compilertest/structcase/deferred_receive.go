package structcase

import "github.com/loov/schedtest"

// Preserve the evaluated result or panic value until the sender runs.
// The earlier defer must wait for the receive and see its adjustment.
func receiveResult(a *schedtest.Actor, in <-chan int, value int) (n int) {
	defer func() {
		a.Step("last")
		n *= 2
	}()
	defer func() {
		n += <-in
	}()
	if value < 0 {
		panic(value)
	}
	return value
}

func DeferredReceive(s *schedtest.Scenario) {
	in := make(chan int)
	s.Go("caller", func(a *schedtest.Actor) {
		value := 5 + a.Choose("base", 2)
		n := receiveResult(a, in, value)
		if n != 2*(value+7) {
			panic("lost result at handoff")
		}
	})
	s.Go("sender", func(*schedtest.Actor) { in <- 7 })
}

func DeferredReceivePanic(s *schedtest.Scenario) {
	in := make(chan int)
	s.Go("caller", func(a *schedtest.Actor) {
		receiveResult(a, in, -2+a.Choose("base", 2))
	})
	s.Go("sender", func(*schedtest.Actor) { in <- 7 })
}
