package setupcase

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Endless, OverBudget, Large, BadGroup, Divide, Bounds, Taken, Unknown)
}

func TestSymmetric(t *testing.T) {
	fixturetest.LaneGraph(t, Symmetric, fixturetest.Partition{States: 3, Steps: 4, Reduced: 2, Edges: 2, RejectedSwap: -1})
}

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Bindings, fixturetest.Expected{States: 15, Steps: 32, Runs: 18, Paths: 24})
	fixturetest.Graph(t, Branches, fixturetest.Expected{States: 35, Steps: 66, Runs: 33, Paths: 90})
	fixturetest.Graph(t, Views, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, DistinctViews, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, DistinctRecords, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Channels, fixturetest.Expected{States: 24, Steps: 40, Runs: 17, Paths: 70})
	fixturetest.Graph(t, Rotate, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Width, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Nested, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, ZeroGlobal, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, TrueGlobal, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
}
