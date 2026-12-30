package waitgroup

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestSnapshotGraphs(t *testing.T) {
	fixturetest.Graph(t, Retry, fixturetest.Expected{States: 37, Steps: 72, Runs: 36, Paths: 164})
	fixturetest.Graph(t, Join, fixturetest.Expected{States: 20, Steps: 40, Runs: 21, Paths: 60})
	fixturetest.Graph(t, Order, fixturetest.Expected{States: 7, Steps: 9, Runs: 3, Paths: 3})
	fixturetest.Graph(t, Zero, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, LoopDefer, Underflow, Overflow, Indirect, DeferredWait)
	fixturetest.RequireSnapshot(t, NoProgress, Spin, Extra, Duplicate, Add, Repeated)
}
