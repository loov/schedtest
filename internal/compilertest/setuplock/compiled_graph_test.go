package setuplock

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Publish", func(t *testing.T) {
		fixturetest.Graph(t, Publish, fixturetest.Expected{States: 12, Steps: 20, Runs: 9, Paths: 16})
	})
	t.Run("Branch", func(t *testing.T) {
		fixturetest.Graph(t, Branch, fixturetest.Expected{States: 11, Steps: 18, Runs: 8, Paths: 16})
	})
	t.Run("Fresh", func(t *testing.T) {
		fixturetest.Graph(t, Fresh, fixturetest.Expected{States: 24, Steps: 50, Runs: 27, Paths: 80})
	})
	t.Run("Overlap", func(t *testing.T) {
		fixturetest.Graph(t, Overlap, fixturetest.Expected{States: 27, Steps: 50, Runs: 24, Paths: 55})
	})
}
