package slices

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestFixedGraphs(t *testing.T) {
	t.Run("Initial", func(t *testing.T) {
		fixturetest.Graph(t, Initial, fixturetest.Expected{States: 5, Steps: 7, Runs: 3, Paths: 3})
	})
	t.Run("BackEdge", func(t *testing.T) {
		fixturetest.Graph(t, BackEdge, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	})
}

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Unbounded, TooLarge, Reinitialize, ClearView, BadSecond, MapField, EscapeField, SaveField, DynamicLinks, ReassignArray)
}
