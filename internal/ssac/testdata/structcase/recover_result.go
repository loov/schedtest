package structcase

import st "github.com/loov/schedtest"

func reportFault(a *st.Actor, data []int, i int, normal bool) (failed bool) {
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
func RecoverBool(s *st.Scenario) {
	data := []int{9, 6}
	s.Go("caller", func(a *st.Actor) {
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

func assignFault(a *st.Actor, data []int, i int) (failed bool) {
	defer func() { failed = recover() != nil }()
	recoverResult(a, data, i)
	return true
}

// On an ordinary return the conditional defer leaves true alone.
// The unconditional assignment must replace it with false.
func RecoveryWrites(s *st.Scenario) {
	data := []int{9, 6}
	s.Go("caller", func(a *st.Actor) {
		i := a.Choose("exit", 4)
		kept := reportFault(a, data, i, true)
		assigned := assignFault(a, data, i)
		a.Step("returned")
		if !kept || assigned != (i != 2) {
			panic("wrong recovery results")
		}
	})
}
