package selectcase

import "github.com/loov/schedtest"

// A bounds fault and an ordinary return reach the same defer. The
// latter must raise the failure at the assertion, not at the return.
func ExpectActor(s *schedtest.Scenario) {
	data := []int{9}
	s.Go("run", func(a *schedtest.Actor) {
		i := a.Choose("index", 2)
		defer func() {
			if recover() == nil {
				panic("missing panic")
			}
		}()
		_ = data[i]
	})
}

func requirePanic[T ~int]() {
	if nil == recover() {
		panic(T(17))
	}
}

func expectDivide(a *schedtest.Actor, i int) {
	defer requirePanic[int]()
	a.Step("divide")
	_ = 1 / i
}

// Only the divide fault should resume the caller.
func ExpectHelper(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		i := a.Choose("divisor", 2)
		expectDivide(a, i)
		a.Step("resumed")
		if i != 0 {
			panic("resumed after failed check")
		}
	})
}

// The second registration can consume the panic first. In that case
// recover in the first registration sees nil and raises its own panic.
func ExpectAfterRecovery(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		defer requirePanic[int]()
		if a.Choose("recover", 2) != 0 {
			defer consume()
			panic(1)
		}
		panic(nil)
	})
}

// A failed assertion in a helper must skip the caller's next step
// and deliver the asserted value to the caller's active recovery.
func ExpectOuter(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		i := a.Choose("divisor", 2)
		var got any
		func() {
			defer func() { got = recover() }()
			expectDivide(a, i)
			a.Step("resumed")
		}()
		if i == 0 && got != nil || i == 1 && got != 17 {
			panic("wrong recovery")
		}
	})
}

// An unexpected panic is replaced only while it is active. The
// runtime error for panic(nil) is also visible to the deferred test.
func UnexpectedPanic(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		defer func() {
			if recover() != nil {
				panic("unexpected non-nil panic")
			}
		}()
		if a.Choose("raise", 2) != 0 {
			panic(nil)
		}
	})
}

func unexpected[T ~int]() {
	if nil != recover() {
		panic(T(13))
	}
}

func replaceDivide(a *schedtest.Actor, i int) {
	defer unexpected[int]()
	a.Step("divide")
	_ = 1 / i
}

// On an ordinary return there is no replacement. After the fault the
// caller must receive the new value instead of the original error.
func UnexpectedHelper(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		i := a.Choose("divisor", 2)
		var got any
		func() {
			defer func() { got = recover() }()
			replaceDivide(a, i)
			a.Step("resumed")
		}()
		if i == 1 && got != nil || i == 0 && got != 13 {
			panic("wrong recovery")
		}
	})
}

func UnexpectedAfterRecovery(s *schedtest.Scenario) {
	s.Go("run", func(a *schedtest.Actor) {
		defer unexpected[int]()
		if a.Choose("recover", 2) != 0 {
			defer consume()
			panic(1)
		}
		panic(1)
	})
}
