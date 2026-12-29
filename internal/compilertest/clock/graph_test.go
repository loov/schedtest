package clock

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestGraphs(t *testing.T) {
	t.Run("Sleepers", func(t *testing.T) {
		fixturetest.Graph(t, Sleepers, fixturetest.Expected{States: 67, Steps: 86, Runs: 27, Paths: 32})
	})
	t.Run("Saturate", func(t *testing.T) {
		fixturetest.Graph(t, Saturate, fixturetest.Expected{States: 6, Steps: 6, Runs: 1, Paths: 1})
	})
	// Equal deadlines can merge even when the managed frame retains different durations.
	t.Run("Variable", func(t *testing.T) {
		fixturetest.Graph(t, Variable, fixturetest.Expected{States: 64, Steps: 104, Runs: 44, Paths: 124, Extra: 6})
	})
	t.Run("Variable/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, Variable, fixturetest.Expected{States: 166, Steps: 288, Runs: 129, Paths: 3506, Extra: 10})
	})
	t.Run("Elapsed", func(t *testing.T) {
		fixturetest.Graph(t, Elapsed, fixturetest.Expected{States: 28, Steps: 36, Runs: 12, Paths: 14})
	})
	t.Run("Extremes", func(t *testing.T) {
		fixturetest.Graph(t, Extremes, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	})
	t.Run("Stamp", func(t *testing.T) {
		fixturetest.Graph(t, Stamp, fixturetest.Expected{States: 12, Steps: 18, Runs: 7, Paths: 10})
	})
	t.Run("Stamp/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, Stamp, fixturetest.Expected{States: 32, Steps: 52, Runs: 21, Paths: 126})
	})
	t.Run("After", func(t *testing.T) {
		fixturetest.Graph(t, After, fixturetest.Expected{States: 61, Steps: 101, Runs: 43, Paths: 92})
	})
	t.Run("After/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, After, fixturetest.Expected{States: 148, Steps: 257, Runs: 115, Paths: 1218})
	})
	t.Run("RepeatedAfter", func(t *testing.T) {
		fixturetest.Graph(t, RepeatedAfter, fixturetest.Expected{States: 6, Steps: 6, Runs: 1, Paths: 1})
	})
	t.Run("Pending", func(t *testing.T) {
		fixturetest.Graph(t, Pending, fixturetest.Expected{States: 68, Steps: 110, Runs: 45, Paths: 139})
	})
	t.Run("Pending/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, Pending, fixturetest.Expected{States: 151, Steps: 256, Runs: 111, Paths: 1937})
	})
	t.Run("Dropped", func(t *testing.T) {
		fixturetest.Graph(t, Dropped, fixturetest.Expected{States: 32, Steps: 58, Runs: 28, Paths: 50})
	})
	t.Run("DelayedReceive", func(t *testing.T) {
		fixturetest.Graph(t, DelayedReceive, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	})
	t.Run("Controlled", func(t *testing.T) {
		fixturetest.Graph(t, Controlled, fixturetest.Expected{States: 48, Steps: 70, Runs: 24, Paths: 39})
	})
	t.Run("Controlled/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, Controlled, fixturetest.Expected{States: 125, Steps: 209, Runs: 88, Paths: 1992})
	})
	t.Run("QuietReset", func(t *testing.T) {
		fixturetest.Graph(t, QuietReset, fixturetest.Expected{States: 15, Steps: 18, Runs: 6, Paths: 6})
	})
	t.Run("QuietReset/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, QuietReset, fixturetest.Expected{States: 17, Steps: 21, Runs: 7, Paths: 9})
	})
	t.Run("ReadThenReset", func(t *testing.T) {
		fixturetest.Graph(t, ReadThenReset, fixturetest.Expected{States: 21, Steps: 28, Runs: 10, Paths: 11})
	})
	t.Run("ReadThenReset/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, ReadThenReset, fixturetest.Expected{States: 59, Steps: 101, Runs: 45, Paths: 252})
	})
	t.Run("Ticking", func(t *testing.T) {
		fixturetest.Graph(t, Ticking, fixturetest.Expected{States: 146, Steps: 210, Runs: 71, Paths: 142})
	})
	t.Run("Ticking/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, Ticking, fixturetest.Expected{States: 414, Steps: 674, Runs: 274, Paths: 9942})
	})
	t.Run("Longest", func(t *testing.T) {
		fixturetest.Graph(t, Longest, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	})
}

func TestRejectedTimers(t *testing.T) {
	for _, setup := range []fixturetest.Setup{Escapes, DroppedLoop, Rebound, Overlap, InvalidTicker, InvalidReset} {
		fixturetest.Reject(t, setup)
	}
}
