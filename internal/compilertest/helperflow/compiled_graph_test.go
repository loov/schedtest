package helperflow

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Lanes, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Loop, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	fixturetest.Graph(t, Repeated, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
}

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Taken, Endless, OverBudget)
	fixturetest.RejectCaseAtSource(t, Dynamic)
}
