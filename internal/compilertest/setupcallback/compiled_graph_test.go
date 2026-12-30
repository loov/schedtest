package setupcallback

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Distinct, fixturetest.Expected{States: 8, Steps: 27, Runs: 20, Paths: 72})
	fixturetest.Graph(t, Loop, fixturetest.Expected{States: 8, Steps: 24, Runs: 17, Paths: 54})
	fixturetest.Graph(t, Pause, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Captured, fixturetest.Expected{States: 2, Steps: 5, Runs: 4, Paths: 4})
	fixturetest.Graph(t, CapturedLoop, fixturetest.Expected{States: 8, Steps: 21, Runs: 14, Paths: 36})
	fixturetest.Graph(t, PollTwice, fixturetest.Expected{States: 4, Steps: 7, Runs: 4, Paths: 4})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Mutable, ActorStore, Escaped, Dynamic, Nil, Foreign)
	fixturetest.RequireSnapshot(t, UnknownCapture, Blocking)
}
