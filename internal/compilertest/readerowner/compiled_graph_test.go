package readerowner

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Grouped, fixturetest.Expected{States: 55, Steps: 122, Runs: 68, Paths: 492})
	fixturetest.Graph(t, Nested, fixturetest.Expected{States: 15, Steps: 27, Runs: 13, Paths: 22})
	fixturetest.Graph(t, Gap, fixturetest.Expected{States: 26, Steps: 43, Runs: 18, Paths: 86})
	fixturetest.Graph(t, Stranded, fixturetest.Expected{States: 51, Steps: 114, Runs: 64, Paths: 448})
	fixturetest.Graph(t, Store, fixturetest.Expected{States: 9, Steps: 12, Runs: 4, Paths: 4})
}
