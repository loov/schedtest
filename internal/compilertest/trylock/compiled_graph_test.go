package trylock

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("WaitReady", func(t *testing.T) {
		fixturetest.Graph(t, WaitReady, fixturetest.Expected{States: 85, Steps: 157, Runs: 73, Paths: 504, Extra: 2})
	})
	t.Run("WaitReady/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, WaitReady, fixturetest.Expected{States: 146, Steps: 266, Runs: 121, Paths: 1441, Extra: 4})
	})
}
