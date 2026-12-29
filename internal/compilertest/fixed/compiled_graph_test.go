package fixed

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Conditional", func(t *testing.T) {
		fixturetest.Graph(t, Conditional, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	})
	t.Run("SelectCall", func(t *testing.T) {
		fixturetest.Graph(t, SelectCall, fixturetest.Expected{States: 5, Steps: 7, Runs: 3, Paths: 3})
	})
	t.Run("Pause", func(t *testing.T) {
		fixturetest.Graph(t, Pause, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	})
}
