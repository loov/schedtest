package loops

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("arithmetic", func(t *testing.T) {
		fixturetest.Graph(t, arithmetic, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	})
	t.Run("branch", func(t *testing.T) {
		fixturetest.Graph(t, branch, fixturetest.Expected{States: 11, Steps: 13, Runs: 3, Paths: 3})
	})
	t.Run("writeHelper", func(t *testing.T) {
		fixturetest.Graph(t, writeHelper, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	})
	t.Run("capturedHelper", func(t *testing.T) {
		fixturetest.Graph(t, capturedHelper, fixturetest.Expected{States: 2, Steps: 3, Runs: 2, Paths: 2})
	})
	t.Run("updates", func(t *testing.T) {
		fixturetest.Graph(t, updates, fixturetest.Expected{States: 71, Steps: 118, Runs: 52, Paths: 140})
	})
	t.Run("reset", func(t *testing.T) {
		fixturetest.Graph(t, reset, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	})
	t.Run("loopBranch", func(t *testing.T) {
		fixturetest.Graph(t, loopBranch, fixturetest.Expected{States: 5, Steps: 7, Runs: 3, Paths: 4})
	})
}
