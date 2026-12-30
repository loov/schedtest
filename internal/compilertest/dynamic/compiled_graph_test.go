package dynamic

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, returnOrder, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, pausingDefer, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, exercise, fixturetest.Expected{States: 7, Steps: 7, Runs: 2, Paths: 2})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, dynamicChannel)
	fixturetest.RequireSnapshot(t, externalDefer, conditionalDefer)
}

func TestFrameGraphs(t *testing.T) {
	fixturetest.Graph(t, recursiveFrames, fixturetest.Expected{States: 10, Steps: 13, Runs: 4, Paths: 4})
	fixturetest.Graph(t, handoffFrames, fixturetest.Expected{States: 14, Steps: 23, Runs: 10, Paths: 18})
	fixturetest.Graph(t, closedFrames, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
}
