package structcase

import "github.com/loov/schedtest"

func reportFault(a *schedtest.Actor, data []int, i int, normal bool) (failed bool) {
	defer func() {
		if recover() != nil {
			failed = true
		}
	}()
	recoverResult(a, data, i)
	return normal
}

// Both invocations park in recoverResult's defer. Keep the first
// result through the second recovery without keeping the choices.
func RecoverBool(s *schedtest.Scenario) {
	data := []int{9, 6}
	s.Go("caller", func(a *schedtest.Actor) {
		first := reportFault(a, data, a.Choose("first", 4), false)
		second := reportFault(a, data, a.Choose("second", 4), false)
		a.Step("returned")
		if first {
			a.Step("first recovered")
		} else {
			a.Step("first normal")
		}
		if second {
			a.Step("second recovered")
		} else {
			a.Step("second normal")
		}
	})
}

func assignFault(a *schedtest.Actor, data []int, i int) (failed bool) {
	defer func() { failed = recover() != nil }()
	recoverResult(a, data, i)
	return true
}

// On an ordinary return the conditional defer leaves true alone.
// The unconditional assignment must replace it with false.
func RecoveryWrites(s *schedtest.Scenario) {
	data := []int{9, 6}
	s.Go("caller", func(a *schedtest.Actor) {
		i := a.Choose("exit", 4)
		kept := reportFault(a, data, i, true)
		assigned := assignFault(a, data, i)
		a.Step("returned")
		if !kept || assigned != (i != 2) {
			panic("wrong recovery results")
		}
	})
}

// An inner recovery must leave the outer registration in place.
// An ordinary inner return must pop it before the second fault.
func outerFault(a *schedtest.Actor, data []int, i int) (failed bool) {
	defer func() { failed = recover() != nil }()
	if reportFault(a, data, i, false) {
		a.Step("inner recovered")
	} else {
		a.Step("inner returned")
	}
	if a.Choose("outer", 2) != 0 {
		panic("outer")
	}
	return false
}

func NestedRecovery(s *schedtest.Scenario) {
	data := []int{9, 6}
	s.Go("caller", func(a *schedtest.Actor) {
		if outerFault(a, data, a.Choose("inner", 4)) {
			a.Step("outer recovered")
		} else {
			a.Step("outer returned")
		}
	})
}

func catchDivision(a *schedtest.Actor, n int) (failed bool) {
	defer func() {
		if recover() != nil {
			failed = true
		}
	}()
	a.Step("divide")
	_ = 10 / n
	return false
}

func CatchDivision(s *schedtest.Scenario) {
	s.Go("caller", func(a *schedtest.Actor) {
		n := a.Choose("divisor", 2)
		if catchDivision(a, n) != (n == 0) {
			panic("wrong result")
		}
		a.Step("returned")
	})
}

func divideTwice(a *schedtest.Actor, n int) {
	if catchDivision(a, n) != (n == 0) {
		panic("first result")
	}
	if catchDivision(a, 1-n) != (n == 1) {
		panic("second result")
	}
}

func NestedDivision(s *schedtest.Scenario) {
	s.Go("actor", func(a *schedtest.Actor) { divideTwice(a, a.Choose("divisor", 2)) })
}
