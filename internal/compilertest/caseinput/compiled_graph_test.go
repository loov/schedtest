package caseinput

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, OnceStep, fixturetest.Expected{States: 19, Steps: 30, Runs: 12, Paths: 26})
	fixturetest.Graph(t, OnceAtomic, fixturetest.Expected{States: 19, Steps: 30, Runs: 12, Paths: 26})
}

func TestArrayDiagnostics(t *testing.T) {
	fixturetest.RejectCaseAtSource(t, UnknownPlane)
	fixturetest.RejectCaseAtSource(t, EmptyRow)
	fixturetest.RejectCaseAtSource(t, Oversize)
	fixturetest.RejectCaseAtSource(t, PointerRow)
}

func TestSyncDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, oncePanic, onceFault, onceNil, onceDefer, onceNested)
	fixturetest.RejectCaseAtSource(t, onceRebind)
	fixturetest.RejectCaseAtSource(t, timeUse)
}
