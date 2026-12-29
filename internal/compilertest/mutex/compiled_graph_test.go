package mutex

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Try", func(t *testing.T) {
		fixturetest.Graph(t, Try, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	})
	t.Run("Counter", func(t *testing.T) {
		fixturetest.Graph(t, Counter, fixturetest.Expected{States: 53, Steps: 99, Runs: 47, Paths: 168})
	})
	t.Run("MethodCounter", func(t *testing.T) {
		fixturetest.Graph(t, MethodCounter, fixturetest.Expected{States: 53, Steps: 99, Runs: 47, Paths: 168})
	})
	t.Run("LoopCounter", func(t *testing.T) {
		fixturetest.Graph(t, LoopCounter, fixturetest.Expected{States: 53, Steps: 99, Runs: 47, Paths: 168})
	})
	t.Run("Reset", func(t *testing.T) {
		fixturetest.Graph(t, Reset, fixturetest.Expected{States: 59, Steps: 139, Runs: 83, Paths: 630})
	})
	t.Run("Split", func(t *testing.T) {
		fixturetest.Graph(t, Split, fixturetest.Expected{States: 6, Steps: 6, Runs: 2, Paths: 2})
	})
	t.Run("Deferred", func(t *testing.T) {
		fixturetest.Graph(t, Deferred, fixturetest.Expected{States: 30, Steps: 44, Runs: 17, Paths: 40})
	})
	t.Run("Slots", func(t *testing.T) {
		fixturetest.Graph(t, Slots, fixturetest.Expected{States: 17, Steps: 33, Runs: 17, Paths: 30})
	})
}
