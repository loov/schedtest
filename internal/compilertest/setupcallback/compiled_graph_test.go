package setupcallback

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Distinct", func(t *testing.T) {
		fixturetest.Graph(t, Distinct, fixturetest.Expected{States: 8, Steps: 27, Runs: 20, Paths: 72})
	})
	t.Run("Loop", func(t *testing.T) {
		fixturetest.Graph(t, Loop, fixturetest.Expected{States: 8, Steps: 24, Runs: 17, Paths: 54})
	})
	t.Run("Pause", func(t *testing.T) {
		fixturetest.Graph(t, Pause, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	})
	t.Run("Captured", func(t *testing.T) {
		fixturetest.Graph(t, Captured, fixturetest.Expected{States: 2, Steps: 5, Runs: 4, Paths: 4})
	})
	t.Run("CapturedLoop", func(t *testing.T) {
		fixturetest.Graph(t, CapturedLoop, fixturetest.Expected{States: 8, Steps: 21, Runs: 14, Paths: 36})
	})
	t.Run("PollTwice", func(t *testing.T) {
		fixturetest.Graph(t, PollTwice, fixturetest.Expected{States: 4, Steps: 7, Runs: 4, Paths: 4})
	})
}
