package indexmem

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Chosen/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, Chosen, fixturetest.Expected{States: 52, Steps: 87, Runs: 38, Paths: 252})
	})
	t.Run("Changed/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, Changed, fixturetest.Expected{States: 36, Steps: 54, Runs: 21, Paths: 70})
	})
}
