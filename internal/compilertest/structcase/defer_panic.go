package structcase

import "github.com/loov/schedtest"

func panicInside(exit, value int) {
	if exit == 2 {
		panic(value + 10)
	}
}

func deferredExit(a *schedtest.Actor, exit, value int) (n int) {
	defer func() {
		a.Step("finish")
		n *= 2
	}()
	panicInside(exit-1, value+10)
	defer func() {
		n += a.Choose("delta", 2)
	}()
	if exit == 1 {
		n = value
		panic(n)
	}
	panicInside(exit, value)
	return value
}

// The first call to panicInside can unwind before the second registration.
// Only an ordinary return publishes the result. A panic keeps the value
// evaluated before either defer runs.
func DeferPanic(s *schedtest.Scenario) {
	var result int
	s.Go("caller", func(a *schedtest.Actor) {
		exit := a.Choose("exit", 4)
		value := 7 + a.Choose("value", 2)
		result = deferredExit(a, exit, value)
	})
	s.Invariant(func() bool { return result == 0 || result == 14 || result == 16 || result == 18 })
}
