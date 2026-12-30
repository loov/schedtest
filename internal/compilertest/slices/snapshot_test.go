package slices

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestSnapshotGraphs(t *testing.T) {
	fixturetest.Graph(t, Push, fixturetest.Expected{States: 151, Steps: 200, Runs: 73, Paths: 280})
	fixturetest.Graph(t, Drop, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Exchange, fixturetest.Expected{States: 405, Steps: 728, Runs: 353, Paths: 2240})
	fixturetest.Graph(t, Roles, fixturetest.Expected{States: 235, Steps: 573, Runs: 344, Paths: 5040})
	fixturetest.Graph(t, Wide, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	fixturetest.Graph(t, Pop, fixturetest.Expected{States: 91, Steps: 170, Runs: 89, Paths: 408})
	fixturetest.Graph(t, Branches, fixturetest.Expected{States: 24, Steps: 40, Runs: 20, Paths: 46})
	fixturetest.Graph(t, Fork, fixturetest.Expected{States: 8, Steps: 8, Runs: 3, Paths: 3})
	fixturetest.Graph(t, Boundary, fixturetest.Expected{States: 14, Steps: 18, Runs: 6, Paths: 6})
	fixturetest.Graph(t, Chain, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Links, fixturetest.Expected{States: 94, Steps: 148, Runs: 61, Paths: 280})
	fixturetest.Graph(t, Relay, fixturetest.Expected{States: 89, Steps: 144, Runs: 61, Paths: 280})
	fixturetest.Graph(t, Deep, fixturetest.Expected{States: 4, Steps: 4, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Setup, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Bulk, fixturetest.Expected{States: 4, Steps: 4, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Recursive, fixturetest.Expected{States: 94, Steps: 148, Runs: 61, Paths: 280})
	fixturetest.Graph(t, Diamond, fixturetest.Expected{States: 4, Steps: 4, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Mutual, fixturetest.Expected{States: 15, Steps: 24, Runs: 10, Paths: 20})
	fixturetest.Graph(t, Grow, fixturetest.Expected{States: 75, Steps: 120, Runs: 53, Paths: 280})
	fixturetest.Graph(t, Overlap, fixturetest.Expected{States: 7, Steps: 7, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Direct, fixturetest.Expected{States: 5, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Offset, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Capture, fixturetest.Expected{States: 74, Steps: 120, Runs: 53, Paths: 280})
	fixturetest.Graph(t, Observe, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Identity, fixturetest.Expected{States: 5, Steps: 5, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Rebind, fixturetest.Expected{States: 75, Steps: 112, Runs: 47, Paths: 80})
	fixturetest.Graph(t, Reassign, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Publish, fixturetest.Expected{States: 63, Steps: 84, Runs: 33, Paths: 80})
	fixturetest.Graph(t, Replace, fixturetest.Expected{States: 83, Steps: 132, Runs: 57, Paths: 280})
	fixturetest.Graph(t, Initial, fixturetest.Expected{States: 5, Steps: 7, Runs: 3, Paths: 3})
	fixturetest.Graph(t, BackEdge, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Unbounded, TooLarge, ClearView, BadSecond, MapField, EscapeField, DynamicLinks, ReassignArray)
	fixturetest.RequireSnapshot(t, Reinitialize, SaveField)
}
