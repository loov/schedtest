package selectcase

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	t.Run("RecoverPanic", func(t *testing.T) {
		fixturetest.Graph(t, RecoverPanic, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	})
	t.Run("HelperRecover", func(t *testing.T) {
		fixturetest.Graph(t, HelperRecover, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	})
	t.Run("Alias", func(t *testing.T) {
		fixturetest.Graph(t, Alias, fixturetest.Expected{States: 6, Steps: 8, Runs: 3, Paths: 4})
	})
	t.Run("Alias/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, Alias, fixturetest.Expected{States: 11, Steps: 16, Runs: 6, Paths: 12})
	})
	t.Run("Directional", func(t *testing.T) {
		fixturetest.Graph(t, Directional, fixturetest.Expected{States: 63, Steps: 160, Runs: 98, Paths: 1750})
	})
	t.Run("Directional/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, Directional, fixturetest.Expected{States: 195, Steps: 560, Runs: 366, Paths: 0})
	})
	t.Run("LateChannel", func(t *testing.T) {
		fixturetest.Graph(t, LateChannel, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	})
	t.Run("LateChannel/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, LateChannel, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	})
	t.Run("Initial", func(t *testing.T) {
		fixturetest.Graph(t, Initial, fixturetest.Expected{States: 5, Steps: 5, Runs: 1, Paths: 1})
	})
	t.Run("Disabled", func(t *testing.T) {
		fixturetest.Graph(t, Disabled, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	})
	t.Run("DeferredProbe", func(t *testing.T) {
		fixturetest.Graph(t, DeferredProbe, fixturetest.Expected{States: 17, Steps: 26, Runs: 10, Paths: 16})
	})
	t.Run("DeferredOrder", func(t *testing.T) {
		fixturetest.Graph(t, DeferredOrder, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	})
	t.Run("DeferredOnly", func(t *testing.T) {
		fixturetest.Graph(t, DeferredOnly, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
	})
	t.Run("DeferredHelper", func(t *testing.T) {
		fixturetest.Graph(t, DeferredHelper, fixturetest.Expected{States: 12, Steps: 18, Runs: 7, Paths: 11})
	})
	t.Run("ReverseClose", func(t *testing.T) {
		fixturetest.Graph(t, ReverseClose, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	})
	t.Run("AtomicClose", func(t *testing.T) {
		fixturetest.Graph(t, AtomicClose, fixturetest.Expected{States: 18, Steps: 26, Runs: 9, Paths: 16})
	})
	t.Run("DeferredOrder/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, DeferredOrder, fixturetest.Expected{States: 4, Steps: 4, Runs: 1, Paths: 1})
	})
	t.Run("DeferredOnly/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, DeferredOnly, fixturetest.Expected{States: 12, Steps: 18, Runs: 7, Paths: 10})
	})
	t.Run("DeferredHelper/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, DeferredHelper, fixturetest.Expected{States: 21, Steps: 33, Runs: 13, Paths: 53})
	})
	t.Run("AtomicClose/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, AtomicClose, fixturetest.Expected{States: 28, Steps: 43, Runs: 16, Paths: 47})
	})
	t.Run("RecoverOnReturn", func(t *testing.T) {
		fixturetest.Graph(t, RecoverOnReturn, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	})
	t.Run("RecoverReplacement", func(t *testing.T) {
		fixturetest.Graph(t, RecoverReplacement, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	})
	t.Run("SharedClose/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, SharedClose, fixturetest.Expected{States: 17, Steps: 25, Runs: 10, Paths: 20})
	})
	t.Run("SharedSend/shared", func(t *testing.T) {
		fixturetest.SharedGraph(t, SharedSend, fixturetest.Expected{States: 13, Steps: 19, Runs: 7, Paths: 18})
	})
	t.Run("ExpectOuter", func(t *testing.T) {
		fixturetest.Graph(t, ExpectOuter, fixturetest.Expected{States: 5, Steps: 6, Runs: 2, Paths: 2})
	})
	t.Run("UnexpectedHelper", func(t *testing.T) {
		fixturetest.Graph(t, UnexpectedHelper, fixturetest.Expected{States: 5, Steps: 6, Runs: 2, Paths: 2})
	})
}
