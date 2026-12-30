//go:build schedtest_ssa

package fixturetest

import (
	"go/token"
	"testing"

	st "github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

func Rejected(setup any, shared bool, reason, file string, line int) {
	register(identify(setup, shared), fixture{rejection: reason, pos: token.Position{Filename: file, Line: line}})
}

func Register[S comparable](setup Setup, shared bool, fixed func() st.Machine[S]) {
	register(identify(setup, shared), graphFixture(setup, shared, fixed))
}

func RegisterFrame[S comparable](setup Setup, name string, fixed func() st.Machine[S]) {
	k := identify(setup, false)
	f := fixtures[k]
	if f.check == nil {
		panic("frame registration without an inline factory")
	}
	f.frames = append(f.frames, frameCheck{name: name, check: graphFixture(setup, false, fixed).check})
	fixtures[k] = f
}

func graphFixture[S comparable](setup Setup, shared bool, fixed func() st.Machine[S]) fixture {
	return fixture{check: func(t *testing.T, want Expected, measure bool) {
		machine := Machine[S]{Fixed: fixed, Model: func(cfg st.ModelConfig) (st.Machine[st.ModelState], error) {
			cfg.SharedMemory = shared
			return st.CompileFixture(cfg, setup, want.CrosscheckSteps, -1)
		}}
		c := machine.Graph(want)
		t.Run("compiled", c.Check)
		t.Run("compare", c.Compare)
		if measure {
			t.Run("allocations", func(t *testing.T) { checkTransitions(t, fixed(), want.Steps) })
		}
	}}
}

func CompileCaseProbe[C any](input C, setup func(*st.Scenario, C)) (st.Machine[st.ModelState], error) {
	return st.CompileCaseProbe(input, setup)
}

func CompileSwap(setup Setup, left int) (st.Machine[st.ModelState], error) {
	return st.CompileSwapFixture(setup, left)
}

func RegisterLanes[S comparable](setup Setup, fixed func() st.Machine[S]) {
	f := graphFixture(setup, false, fixed)
	machine := func(swap int) Machine[S] {
		return Machine[S]{Fixed: fixed, Model: func(cfg st.ModelConfig) (st.Machine[st.ModelState], error) {
			return st.CompileFixture(cfg, setup, 0, swap)
		}}
	}
	f.lanes = func(t *testing.T, w Partition) {
		m := machine(w.RejectedSwap)
		lanes := m.Lanes(fixtureargs.Lanes{States: w.States, Steps: w.Steps, Reduced: w.Reduced, Edges: w.Edges, RejectedSwap: w.RejectedSwap, DropLiteral: w.DropLiteral})
		t.Run("compiled", lanes.Check)
		t.Run("compare", lanes.Compare)
		if w.Runs != 0 {
			graph := m.Graph(Expected{States: w.States, Steps: w.Steps, Runs: w.Runs, Paths: w.Paths})
			t.Run("graph/compiled", graph.Check)
			t.Run("graph/compare", graph.Compare)
		}
	}
	f.replay = func(t *testing.T, w fixtureargs.Replay) {
		c := machine(-1).Replay(w)
		t.Run("compiled", c.Check)
		t.Run("compare", c.Compare)
	}
	register(identify(setup, false), f)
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
