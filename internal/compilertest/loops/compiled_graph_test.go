package loops

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, arithmetic, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, branch, fixturetest.Expected{States: 11, Steps: 13, Runs: 3, Paths: 3})
	fixturetest.Graph(t, writeHelper, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, capturedHelper, fixturetest.Expected{States: 2, Steps: 3, Runs: 2, Paths: 2})
	fixturetest.Graph(t, updates, fixturetest.Expected{States: 71, Steps: 118, Runs: 52, Paths: 140})
	fixturetest.Graph(t, reset, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	fixturetest.Graph(t, loopBranch, fixturetest.Expected{States: 5, Steps: 7, Runs: 3, Paths: 4})
}

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, changing, allocating, growingText, helperBudget)
	fixturetest.RejectAtSource(t, loopUnmatched, loopInitial, loopWrong, loopPartial, loopPartialHelper, loopDeferred, loopRead)
	fixturetest.RequireFixed(t, unlimited, descending, overBudget, skipIncrement, skipTest, wrapping)
}
