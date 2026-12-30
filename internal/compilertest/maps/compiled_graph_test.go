package maps

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, FinalWrite, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Nested, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	fixturetest.Graph(t, Repeated, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Totals, fixturetest.Expected{States: 7, Steps: 7, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Forward, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Parameter, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Borrow, fixturetest.Expected{States: 5, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Missing, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, LocalRange, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	fixturetest.Graph(t, LocalDead, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Range, fixturetest.Expected{States: 5, Steps: 5, Runs: 3, Paths: 3})
	fixturetest.Graph(t, Erase, fixturetest.Expected{States: 3, Steps: 5, Runs: 3, Paths: 3})
	fixturetest.Graph(t, Alias, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Merge, fixturetest.Expected{States: 8, Steps: 12, Runs: 6, Paths: 6})
	fixturetest.Graph(t, Group, fixturetest.Expected{States: 26, Steps: 54, Runs: 29, Paths: 90})
	fixturetest.SharedGraph(t, Alias, fixturetest.Expected{States: 21, Steps: 22, Runs: 2, Paths: 2})
	fixturetest.SharedGraph(t, Merge, fixturetest.Expected{States: 30, Steps: 57, Runs: 29, Paths: 90})
	fixturetest.SharedGraph(t, Range, fixturetest.Expected{States: 13, Steps: 13, Runs: 3, Paths: 3})
	// Shared memory adds a separate step for each of the 1,024 stores.
	fixturetest.Graph(t, FullTable, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1, CrosscheckSteps: 4096})

}

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Rebound, Unsupported, NilWrite, CheckWrite, TooLarge, Growing)
	fixturetest.RejectAtSource(t, UnknownSize, MapEscape, ChangedOperand, PausedOperand)
	fixturetest.SharedRejectAtSource(t, Borrow, LocalRange)
}
