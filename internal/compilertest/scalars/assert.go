package scalars

import (
	"time"

	"github.com/loov/schedtest"
)

// Assert has a successful branch and failures both before and after a
// pause. An assertion wins over an invariant that fails in the same step.
func Assert(s *schedtest.Scenario) {
	var count int
	s.Go("worker", func(a *schedtest.Actor) {
		n := a.Choose("value", 4)
		if n == 0 {
			return
		}
		if n == 1 {
			a.Fatal()
		}
		if n == 2 {
			count = n
			a.Fatal("count", count, uint64(1<<63), false)
		}
		count = 1
		a.Fatalf("prior=%d byte=%T ready=%t %%", count, int8(-3), a.Step("report"))
		count = 9
	})
	s.Invariant(func() bool { return count < 2 })
}

func SharedArgs(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		args := []any{1}
		args[0] = 2
		a.Fatal(args...)
	})
}
func LateStore(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		var args [1]any
		a.Fatal(args[:]...)
		args[0] = 1
	})
}
func AliasArgs(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		args := []any{1}
		alias := args
		if a.Step("pause") {
			a.Fatal(alias...)
		}
		a.Fatal(args...)
	})
}
func PointerArg(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { var n int; a.Fatal(&n) })
}
func HelperArg(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { assertHelper(a) })
}
func assertHelper(a *schedtest.Actor) { a.Fatal("inside helper") }
func DynamicWidth(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { a.Fatalf("%*d", 1, 2) })
}
func Repeated(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) {
		for a.Step("retry") {
			a.Fatal("again")
		}
	})
}

// Both calls use the same variadic backing in the original helper.
// The second expansion must use its own parameter and saved load.
func HelperValues(s *schedtest.Scenario) {
	var data [2]int
	s.Go("worker", func(a *schedtest.Actor) {
		data[1] = 7
		assertValues(a, 0, &data[1])
		assertValues(a, 3, &data[1])
	})
}

func assertValues[T ~int](a *schedtest.Actor, n T, p *int) {
	if n != 0 {
		a.Fatalf("n=%d prior=%d ready=%t", n, *p, a.Step("report"))
	}
}

func HelperAliasArgs(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { assertAlias(a) })
}

func assertAlias(a *schedtest.Actor) {
	args := []any{1}
	if a.Step("alias") {
		a.Fatal(args...)
	}
	a.Fatal(args...)
}

func HelperPointerArg(s *schedtest.Scenario) {
	s.Go("worker", func(a *schedtest.Actor) { assertPointer(a) })
}

func assertPointer(a *schedtest.Actor) {
	var n int
	a.Fatal(&n)
}

type code int8

func (code) String() string { panic("assertion invoked String") }
func failNumber[T ~int8](a *schedtest.Actor, n T) {
	a.Fatalf("%T %v %d %t", n, n, n, a.Step("saved"))
}
func NamedAssertion(s *schedtest.Scenario) {
	s.Go("number", func(a *schedtest.Actor) { failNumber(a, code(a.Choose("pick", 2)-1)) })
}
func DurationAssertion(s *schedtest.Scenario) {
	s.Go("elapsed", func(a *schedtest.Actor) {
		before := time.Now()
		time.Sleep(3)
		d := time.Since(before)
		a.Fatalf("%T %v %d", d, d, d)
	})
}

type assertError int

func (assertError) Error() string { return "bad" }
func NamedError(s *schedtest.Scenario) {
	s.Go("error", func(a *schedtest.Actor) { a.Fatal(assertError(2)) })
}
