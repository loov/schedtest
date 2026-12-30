package progress

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, namedRows, fixturetest.Expected{States: 6, Steps: 7, Runs: 4, Paths: 4})
	fixturetest.Graph(t, dynamicOptions, fixturetest.Expected{States: 5, Steps: 8, Runs: 5, Paths: 5})
	fixturetest.Graph(t, snapshotOptions, fixturetest.Expected{States: 4, Steps: 7, Runs: 4, Paths: 4})
	fixturetest.Graph(t, arrayOptions, fixturetest.Expected{States: 5, Steps: 7, Runs: 4, Paths: 4})
	fixturetest.Graph(t, copyOptions, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, arrayAcrossPause, fixturetest.Expected{States: 5, Steps: 6, Runs: 2, Paths: 2})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Duplicate, Invalid, Empty)
	fixturetest.RequireSnapshot(t, WriteArray)
	fixturetest.RejectAtSource(t, emptyNames, maybeEmpty, manyNames)
	fixturetest.RequireSnapshot(t, sharedArrayDestination, sharedArraySource)
	fixturetest.RejectCaseAtSource(t, Dynamic)
}

func TestFrameGraphs(t *testing.T) {
	fixturetest.Graph(t, helperOptions, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
}
