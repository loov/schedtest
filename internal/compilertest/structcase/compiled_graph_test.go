package structcase

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	// At the second commit, pick no longer needs the input that distinguished 1+2 from 3+0.
	t.Run("NestedBranches", func(t *testing.T) {
		fixturetest.Graph(t, NestedBranches, fixturetest.Expected{States: 34, Steps: 46, Runs: 13, Paths: 16, Extra: 4})
	})
	t.Run("Recursion", func(t *testing.T) {
		fixturetest.Graph(t, Recursion, fixturetest.Expected{States: 61, Steps: 75, Runs: 15, Paths: 15})
	})
	t.Run("Trees", func(t *testing.T) {
		fixturetest.Graph(t, Trees, fixturetest.Expected{States: 5, Steps: 5, Runs: 1, Paths: 1})
	})
	t.Run("Closures", func(t *testing.T) {
		fixturetest.Graph(t, Closures, fixturetest.Expected{States: 8, Steps: 9, Runs: 2, Paths: 2})
	})
	t.Run("CounterPair", func(t *testing.T) {
		fixturetest.Graph(t, CounterPair, fixturetest.Expected{States: 10, Steps: 11, Runs: 2, Paths: 2})
	})
	t.Run("CapturedCell", func(t *testing.T) {
		fixturetest.Graph(t, CapturedCell, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	})
	t.Run("SwitchClosure", func(t *testing.T) {
		fixturetest.Graph(t, SwitchClosure, fixturetest.Expected{States: 8, Steps: 9, Runs: 2, Paths: 2})
	})
	t.Run("ActorCapture", func(t *testing.T) {
		fixturetest.Graph(t, ActorCapture, fixturetest.Expected{States: 8, Steps: 9, Runs: 2, Paths: 2})
	})
	t.Run("RepeatedLocalClosures", func(t *testing.T) {
		fixturetest.Graph(t, RepeatedLocalClosures, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	})
	t.Run("Fields", func(t *testing.T) {
		fixturetest.Graph(t, Fields, fixturetest.Expected{States: 14, Steps: 20, Runs: 7, Paths: 8})
	})
	t.Run("Loop", func(t *testing.T) {
		fixturetest.Graph(t, Loop, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	})
	t.Run("Nested", func(t *testing.T) {
		fixturetest.Graph(t, Nested, fixturetest.Expected{States: 38, Steps: 52, Runs: 15, Paths: 16})
	})
	t.Run("Results", func(t *testing.T) {
		fixturetest.Graph(t, Results, fixturetest.Expected{States: 11, Steps: 11, Runs: 2, Paths: 2})
	})
	t.Run("Repeat", func(t *testing.T) {
		fixturetest.Graph(t, Repeat, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	})
	t.Run("Initialized", func(t *testing.T) {
		fixturetest.Graph(t, Initialized, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	})
	t.Run("Escape", func(t *testing.T) {
		fixturetest.Graph(t, Escape, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	})
	t.Run("ElementArg", func(t *testing.T) {
		fixturetest.Graph(t, ElementArg, fixturetest.Expected{States: 12, Steps: 13, Runs: 4, Paths: 4})
	})
	t.Run("ArrayArg", func(t *testing.T) {
		fixturetest.Graph(t, ArrayArg, fixturetest.Expected{States: 3, Steps: 3, Runs: 2, Paths: 2})
	})
	t.Run("RebindElement", func(t *testing.T) {
		fixturetest.Graph(t, RebindElement, fixturetest.Expected{States: 8, Steps: 8, Runs: 3, Paths: 3})
	})
	t.Run("BoundedIndex", func(t *testing.T) {
		fixturetest.Graph(t, BoundedIndex, fixturetest.Expected{States: 4, Steps: 4, Runs: 2, Paths: 2})
	})
}
