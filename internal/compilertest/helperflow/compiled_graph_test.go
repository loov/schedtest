package helperflow

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.LaneGraph(t, Lanes, fixturetest.Partition{States: 3, Steps: 4, Reduced: 2, Edges: 2, RejectedSwap: -1, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Loop, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	fixturetest.Graph(t, Repeated, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Taken, Endless)
	fixturetest.RequireSnapshot(t, OverBudget)
	fixturetest.RejectCaseAtSource(t, Dynamic)
}
