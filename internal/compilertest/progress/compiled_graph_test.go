package progress

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("namedRows", func(t *testing.T) {
		fixturetest.Graph(t, namedRows, fixturetest.Expected{States: 6, Steps: 7, Runs: 4, Paths: 4})
	})
	t.Run("dynamicOptions", func(t *testing.T) {
		fixturetest.Graph(t, dynamicOptions, fixturetest.Expected{States: 5, Steps: 8, Runs: 5, Paths: 5})
	})
	t.Run("snapshotOptions", func(t *testing.T) {
		fixturetest.Graph(t, snapshotOptions, fixturetest.Expected{States: 4, Steps: 7, Runs: 4, Paths: 4})
	})
	t.Run("arrayOptions", func(t *testing.T) {
		fixturetest.Graph(t, arrayOptions, fixturetest.Expected{States: 5, Steps: 7, Runs: 4, Paths: 4})
	})
	t.Run("copyOptions", func(t *testing.T) {
		fixturetest.Graph(t, copyOptions, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	})
	t.Run("arrayAcrossPause", func(t *testing.T) {
		fixturetest.Graph(t, arrayAcrossPause, fixturetest.Expected{States: 5, Steps: 6, Runs: 2, Paths: 2})
	})
}
