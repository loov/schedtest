package selectcase

import (
	"sync"

	"github.com/loov/schedtest"
)

func ScalarPanic(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *schedtest.Actor) {
		n := a.Choose("payload", 7)
		mu.Lock()
		defer mu.Unlock()
		switch n {
		case 1:
			panic(n)
		case 2:
			panic("1")
		case 3:
			panic(byte(n))
		case 4:
			panic(uint64(1 << 63))
		case 5:
			panic(a.Step("here"))
		case 6:
			panic(rune(-1))
		}
	})
}

func PointerPanic(s *schedtest.Scenario) {
	var n int
	s.Go("run", func(*schedtest.Actor) { panic(&n) })
}
func NilPanic(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) { panic(nil) })
}
func BoxedPanic(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		var v any = true
		if a.Choose("pick", 2) > 0 {
			v = "true"
		}
		panic(v)
	})
}
func RecoverPanic(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) {
		defer func() { recover() }()
		panic(1)
	})
}

func panicAt(a *schedtest.Actor, n int) int {
	switch n {
	case 1:
		panic(n)
	case 2:
		panic("1")
	case 3:
		panic(byte(n))
	case 4:
		panic(uint64(1 << 63))
	case 5:
		panic(a.Step("here"))
	case 6:
		panic(rune(-1))
	}
	return n
}

func HelperPanic(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *schedtest.Actor) {
		n := a.Choose("payload", 7)
		mu.Lock()
		defer mu.Unlock()
		if panicAt(a, n) != 0 {
			panic("bad return")
		}
	})
}

func closurePanic(a *schedtest.Actor, n int) {
	f := func() {
		if n != 0 {
			panic(n)
		}
	}
	if n == 5 {
		a.Step("here")
	}
	f()
}

func ClosurePanic(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *schedtest.Actor) {
		n := a.Choose("payload", 7)
		mu.Lock()
		defer mu.Unlock()
		closurePanic(a, n)
	})
}

func panicPointer(n int) {
	if n != 0 {
		panic(&n)
	}
}

func helperPointerPanic(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) { panicPointer(a.Choose("payload", 2)) })
}

type panicCode[T any] int
type panicAlias = panicCode[string]

func alwaysPanic(a *schedtest.Actor, n int) {
	switch n {
	case 1:
		panic(n)
	case 2:
		panic(panicAlias(2))
	case 3:
		panic(panicCode[byte](2))
	case 4:
		panic("alias")
	case 5:
		a.Step("here")
		panic(n)
	default:
		panic("last")
	}
}

func PanicOnly(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *schedtest.Actor) {
		n := a.Choose("payload", 7)
		mu.Lock()
		defer mu.Unlock()
		if n != 0 {
			alwaysPanic(a, n)
			a.Step("unreachable")
		}
	})
}

type panicString int

func (panicString) String() string      { return "custom" }
func methodPanic()                      { panic(panicString(3)) }
func MethodPanic(s *schedtest.Scenario) { s.Go("run", func(*schedtest.Actor) { methodPanic() }) }
func latePanic()                        { panic(3) }
func NonterminalPanic(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		defer latePanic()
		a.Step("must run first")
	})
}
func DivideDefer(s *schedtest.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *schedtest.Actor) {
		mu.Lock()
		defer mu.Unlock()
		_ = 1 % a.Choose("divisor", 2)
	})
}

func consume() { recover() }

func NestedRecover(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) {
		defer func() { consume() }()
		panic(1)
	})
}
func RecoverBuiltin(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) {
		defer recover()
		panic(1)
	})
}
func catchInHelper() {
	defer consume()
	panic(1)
}
func HelperRecover(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		catchInHelper()
		a.Step("continue")
	})
}

func ErrorNilPanic(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) { panic(error(nil)) })
}

func TypedNilPanic(s *schedtest.Scenario) {
	s.Go("run", func(*schedtest.Actor) { panic((*int)(nil)) })
}
