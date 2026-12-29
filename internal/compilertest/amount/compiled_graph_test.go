package amount

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Credits", func(t *testing.T) {
		fixturetest.Graph(t, Credits, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	})
	t.Run("Select", func(t *testing.T) {
		fixturetest.Graph(t, Select, fixturetest.Expected{States: 11, Steps: 16, Runs: 7, Paths: 8})
	})
	t.Run("Charges", func(t *testing.T) {
		fixturetest.Graph(t, Charges, fixturetest.Expected{States: 3, Steps: 3, Runs: 2, Paths: 2})
	})
}
