package rwmutex

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, TryRead, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, TryWrite, fixturetest.Expected{States: 5, Steps: 5, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Setup, fixturetest.Expected{States: 1, Steps: 1, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Readers, fixturetest.Expected{States: 68, Steps: 136, Runs: 69, Paths: 576})
	fixturetest.Graph(t, Mixed, fixturetest.Expected{States: 20, Steps: 30, Runs: 11, Paths: 21})
	fixturetest.Graph(t, Nested, fixturetest.Expected{States: 19, Steps: 29, Runs: 11, Paths: 21})
	fixturetest.SharedGraph(t, Mixed, fixturetest.Expected{States: 52, Steps: 81, Runs: 30, Paths: 380})
	fixturetest.SharedGraph(t, SharedField, fixturetest.Expected{States: 157, Steps: 331, Runs: 175, Paths: 16100})
	fixturetest.Graph(t, LockerCalls, fixturetest.Expected{States: 13, Steps: 19, Runs: 7, Paths: 10})
	fixturetest.SharedGraph(t, LockerCalls, fixturetest.Expected{States: 33, Steps: 50, Runs: 18, Paths: 78})
	fixturetest.Graph(t, SharedReaders, fixturetest.Expected{States: 68, Steps: 136, Runs: 69, Paths: 576})
	fixturetest.Graph(t, BoxedMutex, fixturetest.Expected{States: 14, Steps: 20, Runs: 7, Paths: 8})
	fixturetest.Graph(t, CapturedLockers, fixturetest.Expected{States: 13, Steps: 19, Runs: 7, Paths: 10})
	fixturetest.SharedGraph(t, CapturedLockers, fixturetest.Expected{States: 51, Steps: 82, Runs: 32, Paths: 406})
	fixturetest.Graph(t, DistinctLockers, fixturetest.Expected{States: 15, Steps: 24, Runs: 10, Paths: 20})
	fixturetest.SharedGraph(t, DistinctLockers, fixturetest.Expected{States: 35, Steps: 60, Runs: 26, Paths: 252})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, DeferredTry, DeferredRead, DeferredWrite)
	fixturetest.RequireSnapshot(t, WrongRead, WrongWrite, Twice, Foreign, Conditional, Different, Loop, Symmetric)
	fixturetest.RejectAtSource(t, EscapeLocker, MutableLocker, ReboundLocker)
	fixturetest.RequireSnapshot(t, WrongLocker)
}
