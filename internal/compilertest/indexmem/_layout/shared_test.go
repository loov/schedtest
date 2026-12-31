package indexmem

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestSharedScalarGraph(t *testing.T) {
	fixturetest.SharedCaseGraph(t, Scalar, func() int { return 2 }, shared_Scalar_machineSSA, fixturetest.Expected{States: 18, Steps: 26, Runs: 10, Paths: 20})
}

func TestSharedPairGraph(t *testing.T) {
	fixturetest.SharedCaseGraph(t, Pair, func() [2]int { return [2]int{4, 2} }, shared_Pair_machineSSA, fixturetest.Expected{States: 18, Steps: 26, Runs: 10, Paths: 20})
}

func TestSharedPointedGraph(t *testing.T) {
	fixturetest.SharedCaseGraph(t, Pointed, func() *int { return new(int) }, shared_Pointed_machineSSA, fixturetest.Expected{States: 27, Steps: 42, Runs: 17, Paths: 70})
}

func TestSharedFieldsGraph(t *testing.T) {
	fixturetest.SharedCaseGraph(t, Fields, func() *Input { return &Input{2, 4} }, shared_Fields_machineSSA, fixturetest.Expected{States: 27, Steps: 42, Runs: 17, Paths: 70})
}

func TestSharedFieldValueGraph(t *testing.T) {
	fixturetest.SharedCaseGraph(t, FieldValue, func() Input { return Input{2, 4} }, shared_FieldValue_machineSSA, fixturetest.Expected{States: 18, Steps: 26, Runs: 10, Paths: 20})
}
