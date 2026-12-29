package clock

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestGraphs(t *testing.T) {
	fixturetest.Graph(t, Sleepers, fixturetest.Expected{States: 67, Steps: 86, Runs: 27, Paths: 32})
	fixturetest.Graph(t, Saturate, fixturetest.Expected{States: 6, Steps: 6, Runs: 1, Paths: 1})
	// Equal deadlines can merge even when the managed frame retains different durations.
	fixturetest.Graph(t, Variable, fixturetest.Expected{States: 64, Steps: 104, Runs: 44, Paths: 124, Extra: 6})
	fixturetest.SharedGraph(t, Variable, fixturetest.Expected{States: 166, Steps: 288, Runs: 129, Paths: 3506, Extra: 10})
	fixturetest.Graph(t, Elapsed, fixturetest.Expected{States: 28, Steps: 36, Runs: 12, Paths: 14})
	fixturetest.Graph(t, Extremes, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Stamp, fixturetest.Expected{States: 12, Steps: 18, Runs: 7, Paths: 10})
	fixturetest.SharedGraph(t, Stamp, fixturetest.Expected{States: 32, Steps: 52, Runs: 21, Paths: 126})
	fixturetest.Graph(t, After, fixturetest.Expected{States: 61, Steps: 101, Runs: 43, Paths: 92})
	fixturetest.SharedGraph(t, After, fixturetest.Expected{States: 148, Steps: 257, Runs: 115, Paths: 1218})
	fixturetest.Graph(t, RepeatedAfter, fixturetest.Expected{States: 6, Steps: 6, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Pending, fixturetest.Expected{States: 68, Steps: 110, Runs: 45, Paths: 139})
	fixturetest.SharedGraph(t, Pending, fixturetest.Expected{States: 151, Steps: 256, Runs: 111, Paths: 1937})
	fixturetest.Graph(t, Dropped, fixturetest.Expected{States: 32, Steps: 58, Runs: 28, Paths: 50})
	fixturetest.Graph(t, DelayedReceive, fixturetest.Expected{States: 6, Steps: 7, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Controlled, fixturetest.Expected{States: 48, Steps: 70, Runs: 24, Paths: 39})
	fixturetest.SharedGraph(t, Controlled, fixturetest.Expected{States: 125, Steps: 209, Runs: 88, Paths: 1992})
	fixturetest.Graph(t, QuietReset, fixturetest.Expected{States: 15, Steps: 18, Runs: 6, Paths: 6})
	fixturetest.SharedGraph(t, QuietReset, fixturetest.Expected{States: 17, Steps: 21, Runs: 7, Paths: 9})
	fixturetest.Graph(t, ReadThenReset, fixturetest.Expected{States: 21, Steps: 28, Runs: 10, Paths: 11})
	fixturetest.SharedGraph(t, ReadThenReset, fixturetest.Expected{States: 59, Steps: 101, Runs: 45, Paths: 252})
	fixturetest.Graph(t, Ticking, fixturetest.Expected{States: 146, Steps: 210, Runs: 71, Paths: 142})
	fixturetest.SharedGraph(t, Ticking, fixturetest.Expected{States: 414, Steps: 674, Runs: 274, Paths: 9942})
	fixturetest.Graph(t, Longest, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
}

func TestRejectedTimers(t *testing.T) {
	for _, setup := range []fixturetest.Setup{Escapes, DroppedLoop, Rebound, Overlap, InvalidTicker, InvalidReset} {
		fixturetest.Reject(t, setup)
	}
}
