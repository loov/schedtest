package atomics

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestFixedGraphs(t *testing.T) {
	t.Run("ConditionalDefer", func(t *testing.T) {
		fixturetest.Graph(t, ConditionalDefer, fixturetest.Expected{States: 6, Steps: 6, Runs: 2, Paths: 2})
	})
	t.Run("ConditionalStores", func(t *testing.T) {
		fixturetest.Graph(t, ConditionalStores, fixturetest.Expected{States: 71, Steps: 132, Runs: 62, Paths: 344})
	})
	t.Run("Deferred", func(t *testing.T) {
		fixturetest.Graph(t, Deferred, fixturetest.Expected{States: 28, Steps: 42, Runs: 15, Paths: 44})
	})
	t.Run("Compete", func(t *testing.T) {
		fixturetest.Graph(t, Compete, fixturetest.Expected{States: 31, Steps: 48, Runs: 19, Paths: 58})
	})
	t.Run("Words", func(t *testing.T) {
		fixturetest.Graph(t, Words, fixturetest.Expected{States: 14, Steps: 14, Runs: 1, Paths: 1})
	})
	t.Run("Argument", func(t *testing.T) {
		fixturetest.Graph(t, Argument, fixturetest.Expected{States: 7, Steps: 8, Runs: 3, Paths: 3})
	})
	t.Run("Repeated", func(t *testing.T) {
		fixturetest.Graph(t, Repeated, fixturetest.Expected{States: 7, Steps: 7, Runs: 1, Paths: 1})
	})
}

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, LoopDefer, Pointer, Box, Address, WriteCheck, Unknown, ConditionalPhi)
}
