package setuphelper

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Branch, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Receivers, fixturetest.Expected{States: 15, Steps: 24, Runs: 10, Paths: 20})
	fixturetest.Graph(t, Modes, fixturetest.Expected{States: 21, Steps: 32, Runs: 13, Paths: 31})
	fixturetest.Graph(t, Distinct, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	fixturetest.Graph(t, Shared, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	fixturetest.Graph(t, Constructors, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	fixturetest.Graph(t, ReturnedArgument, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})

}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, CapturedStore, Recursive, Nil)
	fixturetest.RequireSnapshot(t, Mutable)
	fixturetest.RejectAtSource(t, ReboundResultInActor, NilResult)
	fixturetest.RequireSnapshot(t, ReboundResult)
	fixturetest.RejectAtSource(t, Lookalike, Rebound, ReboundInActor, NilReceiver)
	fixturetest.RequireSnapshot(t, Closure, WrongReceiver)
}
