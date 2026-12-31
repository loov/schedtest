package effects

import (
	"testing"

	"github.com/loov/schedtest"
)

func runtimeDivide(s *schedtest.Scenario) {
	s.Go("divide", func(a *schedtest.Actor) {
		_ = 1 / a.Choose("divisor", 2)
	})
}

func invalidMake(s *schedtest.Scenario) {
	s.Go("make", func(a *schedtest.Actor) {
		_ = make([]int, a.Choose("n", 3), 1)
	})
}

func invalidLow(s *schedtest.Scenario) {
	s.Go("low", func(a *schedtest.Actor) {
		q := []int{1, 2}
		_ = q[a.Choose("n", 3):1]
	})
}

func invalidMax(s *schedtest.Scenario) {
	s.Go("max", func(a *schedtest.Actor) {
		var q [2]int
		_ = q[0:0:uint64(a.Choose("n", 2)-1)]
	})
}

func invalidHigh(s *schedtest.Scenario) {
	s.Go("high", func(a *schedtest.Actor) {
		q := []int{1}
		_ = q[:a.Choose("n", 3)]
	})
}

func TestCompiledRuntimeFaultReplay(t *testing.T) {
	for name, setup := range map[string]func(*schedtest.Scenario){
		"divide": runtimeDivide,
		"low":    invalidLow,
		"max":    invalidMax,
		"high":   invalidHigh,
		"make":   invalidMake,
	} {
		t.Run(name, func(t *testing.T) {
			m, err := schedtest.Compile(setup)
			if err != nil {
				t.Fatal(err)
			}
			_, failure := m.Explore(schedtest.Options{})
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
