package indexmem

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.SharedGraph(t, Chosen, fixturetest.Expected{States: 52, Steps: 87, Runs: 38, Paths: 252})
	fixturetest.SharedGraph(t, Changed, fixturetest.Expected{States: 36, Steps: 54, Runs: 21, Paths: 70})
	fixturetest.SharedGraph(t, Replace, fixturetest.Expected{States: 49, Steps: 77, Runs: 31, Paths: 210})
	fixturetest.SharedGraph(t, Shift, fixturetest.Expected{States: 49, Steps: 77, Runs: 31, Paths: 210})
	fixturetest.Graph(t, Returned, fixturetest.Expected{States: 13, Steps: 19, Runs: 8, Paths: 9})
	fixturetest.SharedGraph(t, Returned, fixturetest.Expected{States: 78, Steps: 132, Runs: 58, Paths: 825})

}
