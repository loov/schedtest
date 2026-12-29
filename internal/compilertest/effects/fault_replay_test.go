package effects

import (
	"testing"

	st "github.com/loov/schedtest"
)

func runtimeDivide(s *st.Scenario) {
	s.Go("divide", func(a *st.Actor) {
		_ = 1 / a.Choose("divisor", 2)
	})
}

func invalidMake(s *st.Scenario) {
	s.Go("make", func(a *st.Actor) {
		_ = make([]int, a.Choose("n", 3), 1)
	})
}

func invalidLow(s *st.Scenario) {
	s.Go("low", func(a *st.Actor) {
		q := []int{1, 2}
		_ = q[a.Choose("n", 3):1]
	})
}

func invalidMax(s *st.Scenario) {
	s.Go("max", func(a *st.Actor) {
		var q [2]int
		_ = q[0:0:uint64(a.Choose("n", 2)-1)]
	})
}

func invalidHigh(s *st.Scenario) {
	s.Go("high", func(a *st.Actor) {
		q := []int{1}
		_ = q[:a.Choose("n", 3)]
	})
}

func TestCompiledRuntimeFaultReplay(t *testing.T) {
	for name, setup := range map[string]func(*st.Scenario){
		"divide": runtimeDivide,
		"low":    invalidLow,
		"max":    invalidMax,
		"high":   invalidHigh,
		"make":   invalidMake,
	} {
		t.Run(name, func(t *testing.T) {
			m, err := st.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(st.Options{})
			if failure == nil {
				t.Fatal("expected a runtime fault")
			}
			got, err := m.ReplayNative(t, failure)
			if err != nil || !got.Reproduced {
				t.Fatal(got, err)
			}
		})
	}
}
