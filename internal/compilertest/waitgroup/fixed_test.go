package waitgroup

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestFixedGraphs(t *testing.T) {
	t.Run("Retry", func(t *testing.T) {
		fixturetest.Graph(t, Retry, fixturetest.Expected{States: 37, Steps: 72, Runs: 36, Paths: 164})
	})
	t.Run("Join", func(t *testing.T) {
		fixturetest.Graph(t, Join, fixturetest.Expected{States: 20, Steps: 40, Runs: 21, Paths: 60})
	})
	t.Run("Order", func(t *testing.T) {
		fixturetest.Graph(t, Order, fixturetest.Expected{States: 7, Steps: 9, Runs: 3, Paths: 3})
	})
	t.Run("Zero", func(t *testing.T) {
		fixturetest.Graph(t, Zero, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	})
}

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, LoopDefer, NoProgress, Spin, Extra, Duplicate, Underflow, Overflow, Add, Indirect, Repeated, DeferredWait)
}
