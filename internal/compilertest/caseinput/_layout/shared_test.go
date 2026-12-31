package caseinput

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func sharedGrid() *grid { return &grid{Cells: [2][3]int{{1, 2, 2}, {2, 3, 1}}, Limit: 7} }

func TestSharedGridGraph(t *testing.T) {
	fixturetest.SharedCaseGraph(t, Grid, sharedGrid, shared_Grid_machineSSA, fixturetest.Expected{States: 102, Steps: 177, Runs: 79, Paths: 990})
}

func TestSharedDynamicRowGraph(t *testing.T) {
	fixturetest.SharedCaseGraph(t, DynamicRow, sharedGrid, shared_DynamicRow_machineSSA, fixturetest.Expected{States: 243, Steps: 422, Runs: 188, Paths: 4290})
}
