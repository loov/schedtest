package setuphelper

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Branch", func(t *testing.T) {
		fixturetest.Graph(t, Branch, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	})
	t.Run("Receivers", func(t *testing.T) {
		fixturetest.Graph(t, Receivers, fixturetest.Expected{States: 15, Steps: 24, Runs: 10, Paths: 20})
	})
	t.Run("Modes", func(t *testing.T) {
		fixturetest.Graph(t, Modes, fixturetest.Expected{States: 21, Steps: 32, Runs: 13, Paths: 31})
	})
}
