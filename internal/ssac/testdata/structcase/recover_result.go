package structcase

import st "github.com/loov/schedtest"

func reportFault(a *st.Actor, data []int, i int) (failed bool) {
	defer func() {
		if recover() != nil {
			failed = true
		}
	}()
	recoverResult(a, data, i)
	return false
}

// Both invocations park in recoverResult's defer. Keep the first
// result through the second recovery without keeping the choices.
func RecoverBool(s *st.Scenario) {
	data := []int{9, 6}
	s.Go("caller", func(a *st.Actor) {
		first := reportFault(a, data, a.Choose("first", 4))
		second := reportFault(a, data, a.Choose("second", 4))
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
