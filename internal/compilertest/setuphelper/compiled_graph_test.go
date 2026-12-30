package setuphelper

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Branch, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Receivers, fixturetest.Expected{States: 15, Steps: 24, Runs: 10, Paths: 20})
	fixturetest.Graph(t, Modes, fixturetest.Expected{States: 21, Steps: 32, Runs: 13, Paths: 31})
}

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Mutable, CapturedStore, Recursive, Nil)
	fixturetest.RejectAtSource(t, ReboundResult, ReboundResultInActor, NilResult)
	fixturetest.RejectAtSource(t, Lookalike, Closure, Rebound, ReboundInActor, NilReceiver, WrongReceiver)
}
