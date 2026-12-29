//go:build schedtest_ssa

package fixturetest

import (
	"testing"

	st "github.com/loov/schedtest"
)

func Rejected(setup Setup, shared bool, reason string) {
	register(setup, shared, fixture{rejection: reason})
}

func Register[S comparable](setup Setup, shared bool, fixed func() st.Machine[S]) {
	register(setup, shared, fixture{check: func(t *testing.T, want Expected) {
		machine := Machine[S]{
			Fixed: fixed,
			Model: func(cfg st.ModelConfig) (st.Machine[st.ModelState], error) {
				cfg.SharedMemory = shared
				return st.ManagedFixture(cfg, setup)
			},
		}
		c := machine.Graph(want)
		t.Run("compiled", c.Check)
		t.Run("compare", c.Compare)
	}})
}

// SharedCaseGraph compares a specialized case with managed frames.
// Make fresh input for each machine, including pointer cases.
func SharedCaseGraph[C any, S comparable](t *testing.T, setup func(*st.Scenario, C), input func() C, fixed func(C) (st.Machine[S], error), want Expected) {
	t.Helper()
	makeGraph := func(t *testing.T) GraphCheck[S] {
		machine := Machine[S]{
			Fixed: func() st.Machine[S] {
				m, err := fixed(input())
				if err != nil {
					t.Fatal(err)
				}
				return m
			},
			Model: func(cfg st.ModelConfig) (st.Machine[st.ModelState], error) {
				cfg.SharedMemory = true
				return st.ManagedCaseFixture(cfg, input(), setup)
			},
		}
		return machine.Graph(want)
	}
	t.Run("compiled", func(t *testing.T) { makeGraph(t).Check(t) })
	t.Run("compare", func(t *testing.T) { makeGraph(t).Compare(t) })
}
