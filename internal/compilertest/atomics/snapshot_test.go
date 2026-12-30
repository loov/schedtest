package atomics

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestSnapshotGraphs(t *testing.T) {
	fixturetest.Graph(t, ConditionalDefer, fixturetest.Expected{States: 6, Steps: 6, Runs: 2, Paths: 2})
	fixturetest.Graph(t, ConditionalStores, fixturetest.Expected{States: 71, Steps: 132, Runs: 62, Paths: 344})
	fixturetest.Graph(t, Deferred, fixturetest.Expected{States: 28, Steps: 42, Runs: 15, Paths: 44})
	fixturetest.Graph(t, Compete, fixturetest.Expected{States: 31, Steps: 48, Runs: 19, Paths: 58})
	fixturetest.Graph(t, Words, fixturetest.Expected{States: 14, Steps: 14, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Argument, fixturetest.Expected{States: 7, Steps: 8, Runs: 3, Paths: 3})
	fixturetest.Graph(t, Repeated, fixturetest.Expected{States: 7, Steps: 7, Runs: 1, Paths: 1})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, LoopDefer, Pointer, Box, Address, WriteCheck, Unknown)
	fixturetest.RequireSnapshot(t, ConditionalPhi)
}
