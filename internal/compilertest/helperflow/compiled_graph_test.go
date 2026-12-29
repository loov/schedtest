package helperflow

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Lanes", func(t *testing.T) {
		fixturetest.Graph(t, Lanes, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	})
}
