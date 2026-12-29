package lockanalysis

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Plain, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Writer, fixturetest.Expected{States: 5, Steps: 5, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Reader, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, NoProbe, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Ignored, fixturetest.Expected{States: 5, Steps: 5, Runs: 1, Paths: 1})
}
