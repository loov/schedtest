package selectcase

import (
	"sync"

	st "github.com/loov/schedtest"
)

func ScalarPanic(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *st.Actor) {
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

func PointerPanic(s *st.Scenario) {
	var n int
	s.Go("run", func(*st.Actor) { panic(&n) })
}
func NilPanic(s *st.Scenario) {
	s.Go("run", func(*st.Actor) { panic(nil) })
}
func BoxedPanic(s *st.Scenario) {
	s.Go("run", func(a *st.Actor) {
		var v any = true
		if a.Choose("pick", 2) > 0 {
			v = "true"
		}
		panic(v)
	})
}
func RecoverPanic(s *st.Scenario) {
	s.Go("run", func(*st.Actor) {
		defer func() { recover() }()
		panic(1)
	})
}

func panicAt(a *st.Actor, n int) int {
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

func HelperPanic(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *st.Actor) {
		n := a.Choose("payload", 7)
		mu.Lock()
		defer mu.Unlock()
		if panicAt(a, n) != 0 {
			panic("bad return")
		}
	})
}

func closurePanic(a *st.Actor, n int) {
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

func ClosurePanic(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *st.Actor) {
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

func helperPointerPanic(s *st.Scenario) {
	s.Go("run", func(a *st.Actor) { panicPointer(a.Choose("payload", 2)) })
}

type panicCode[T any] int
type panicAlias = panicCode[string]

func alwaysPanic(a *st.Actor, n int) {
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

func PanicOnly(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *st.Actor) {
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

func (panicString) String() string { return "custom" }
func methodPanic()                 { panic(panicString(3)) }
func MethodPanic(s *st.Scenario)   { s.Go("run", func(*st.Actor) { methodPanic() }) }
func latePanic()                   { panic(3) }
func NonterminalPanic(s *st.Scenario) {
	s.Go("run", func(a *st.Actor) {
		defer latePanic()
		a.Step("must run first")
	})
}
func DivideDefer(s *st.Scenario) {
	var mu sync.Mutex
	s.Go("run", func(a *st.Actor) {
		mu.Lock()
		defer mu.Unlock()
		_ = 1 % a.Choose("divisor", 2)
	})
}

func consume() { recover() }

func NestedRecover(s *st.Scenario) {
	s.Go("run", func(*st.Actor) {
		defer func() { consume() }()
		panic(1)
	})
}
func RecoverBuiltin(s *st.Scenario) {
	s.Go("run", func(*st.Actor) {
		defer recover()
		panic(1)
	})
}
func catchInHelper() {
	defer consume()
	panic(1)
}
func HelperRecover(s *st.Scenario) {
	s.Go("run", func(a *st.Actor) {
		catchInHelper()
		a.Step("continue")
	})
}

func ErrorNilPanic(s *st.Scenario) {
	s.Go("run", func(*st.Actor) { panic(error(nil)) })
}

func TypedNilPanic(s *st.Scenario) {
	s.Go("run", func(*st.Actor) { panic((*int)(nil)) })
}
