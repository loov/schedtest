package rowcopy

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Copy", func(t *testing.T) {
		fixturetest.Graph(t, Copy, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	})
}
