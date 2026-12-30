package setupglobal

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Push, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Joined, fixturetest.Expected{States: 3, Steps: 3, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Reset, fixturetest.Expected{States: 3, Steps: 3, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Relay, fixturetest.Expected{States: 11, Steps: 20, Runs: 10, Paths: 10})
	fixturetest.Graph(t, Lanes, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, ActorOnly, fixturetest.Expected{States: 2, Steps: 48, Runs: 47, Paths: 47})
	fixturetest.Graph(t, Before, fixturetest.Expected{States: 2, Steps: 48, Runs: 47, Paths: 47})
	fixturetest.Graph(t, HelperOnly, fixturetest.Expected{States: 9, Steps: 198, Runs: 190, Paths: 283})
	fixturetest.Graph(t, Declared, fixturetest.Expected{States: 10, Steps: 17, Runs: 8, Paths: 9})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, EarlyCopy, Composite, Imported, FromInit)
	fixturetest.RequireSnapshot(t, ReadsReceiver, CapturesReceiver, ReusesReceiver, StoredReceiver, ReadsInHelper)
}
