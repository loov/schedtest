//go:build schedtest_ssa

package fixturetest

import (
	"go/token"
	"runtime"
	"testing"

	"github.com/loov/schedtest"
	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

func register(k key, f fixture) {
	if _, ok := fixtures[k]; ok {
		panic("duplicate fixture for " + runtime.FuncForPC(k.pc).Name())
	}
	fixtures[k] = f
}

func Rejected(setup any, shared bool, reason, file, trimmed string, line int) {
	register(identify(setup, shared), fixture{rejection: reason, trimmed: trimmed, pos: token.Position{Filename: file, Line: line}})
}

func Register[S comparable](setup Setup, shared bool, snapshot func() schedtest.Machine[S]) {
	register(identify(setup, shared), graphFixture(setup, shared, snapshot))
}

func graphFixture[S comparable](setup Setup, shared bool, snapshot func() schedtest.Machine[S]) fixture {
	return fixture{check: func(t *testing.T, want Expected, measure bool) {
		machine := Machine[S]{Snapshot: snapshot, Managed: func(cfg schedtest.ModelConfig) (schedtest.Machine[schedtest.ModelState], error) {
			cfg.SharedMemory = shared
			return schedtest.CompileFixture(cfg, setup, want.CrosscheckSteps, -1)
		}}
		c := machine.Graph(want)
		t.Run("compiled", c.Check)
		t.Run("compare", c.Compare)
		if measure {
			t.Run("allocations", func(t *testing.T) { checkTransitions(t, snapshot(), want.Steps) })
		}
	}}
}

func CompileCaseProbe[C any](input C, setup func(*schedtest.Scenario, C)) (schedtest.Compiled, error) {
	return schedtest.CompileCaseProbe(input, setup)
}

func CompileSwap(setup Setup, left int) (schedtest.Compiled, error) {
	return schedtest.CompileSwapFixture(setup, left)
}

func RegisterLanes[S comparable](setup Setup, snapshot func() schedtest.Machine[S]) {
	f := graphFixture(setup, false, snapshot)
	machine := func(swap int) Machine[S] {
		return Machine[S]{Snapshot: snapshot, Managed: func(cfg schedtest.ModelConfig) (schedtest.Machine[schedtest.ModelState], error) {
			return schedtest.CompileFixture(cfg, setup, 0, swap)
		}}
	}
	f.lanes = func(t *testing.T, w Partition) {
		m := machine(w.RejectedSwap)
		lanes := m.Lanes(w)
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
func SharedCaseGraph[C any, S comparable](t *testing.T, setup func(*schedtest.Scenario, C), input func() C, snapshot func(C) (schedtest.Machine[S], error), want Expected) {
	t.Helper()
	makeGraph := func(t *testing.T) GraphCheck[S] {
		machine := Machine[S]{
			Snapshot: func() schedtest.Machine[S] {
				m, err := snapshot(input())
				if err != nil {
					t.Fatal(err)
				}
				return m
			},
			Managed: func(cfg schedtest.ModelConfig) (schedtest.Machine[schedtest.ModelState], error) {
				cfg.SharedMemory = true
				return schedtest.ManagedCaseFixture(cfg, input(), setup)
			},
		}
		return machine.Graph(want)
	}
	t.Run("compiled", func(t *testing.T) { makeGraph(t).Check(t) })
	t.Run("compare", func(t *testing.T) { makeGraph(t).Compare(t) })
}
