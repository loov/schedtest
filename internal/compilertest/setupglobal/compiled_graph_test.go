package setupglobal

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("Push", func(t *testing.T) {
		fixturetest.Graph(t, Push, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	})
	t.Run("Joined", func(t *testing.T) {
		fixturetest.Graph(t, Joined, fixturetest.Expected{States: 3, Steps: 3, Runs: 2, Paths: 2})
	})
	t.Run("Reset", func(t *testing.T) {
		fixturetest.Graph(t, Reset, fixturetest.Expected{States: 3, Steps: 3, Runs: 2, Paths: 2})
	})
	t.Run("Relay", func(t *testing.T) {
		fixturetest.Graph(t, Relay, fixturetest.Expected{States: 11, Steps: 20, Runs: 10, Paths: 10})
	})
	t.Run("Lanes", func(t *testing.T) {
		fixturetest.Graph(t, Lanes, fixturetest.Expected{States: 3, Steps: 4, Runs: 2, Paths: 2})
	})
	t.Run("ActorOnly", func(t *testing.T) {
		fixturetest.Graph(t, ActorOnly, fixturetest.Expected{States: 2, Steps: 48, Runs: 47, Paths: 47})
	})
	t.Run("Before", func(t *testing.T) {
		fixturetest.Graph(t, Before, fixturetest.Expected{States: 2, Steps: 48, Runs: 47, Paths: 47})
	})
	t.Run("HelperOnly", func(t *testing.T) {
		fixturetest.Graph(t, HelperOnly, fixturetest.Expected{States: 9, Steps: 198, Runs: 190, Paths: 283})
	})
	t.Run("Declared", func(t *testing.T) {
		fixturetest.Graph(t, Declared, fixturetest.Expected{States: 10, Steps: 17, Runs: 8, Paths: 9})
	})
}
