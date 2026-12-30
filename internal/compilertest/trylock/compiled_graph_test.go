package trylock

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	// Only the managed frame retains the copy checker after a signal without waiters.
	fixturetest.Graph(t, WaitReady, fixturetest.Expected{States: 85, Steps: 157, Runs: 73, Paths: 504, Extra: 2})
	fixturetest.SharedGraph(t, WaitReady, fixturetest.Expected{States: 146, Steps: 266, Runs: 121, Paths: 1441, Extra: 4})
	fixturetest.Graph(t, Condition, fixturetest.Expected{States: 11, Steps: 17, Runs: 7, Paths: 10})
	fixturetest.Graph(t, TryShared, fixturetest.Expected{States: 31, Steps: 46, Runs: 17, Paths: 44})
	fixturetest.Graph(t, TryWhileRead, fixturetest.Expected{States: 26, Steps: 39, Runs: 15, Paths: 38})
	fixturetest.Graph(t, MustHold, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Plain, fixturetest.Expected{States: 16, Steps: 22, Runs: 8, Paths: 11})
	fixturetest.Graph(t, Read, fixturetest.Expected{States: 68, Steps: 141, Runs: 74, Paths: 672})
	fixturetest.Graph(t, Windows, fixturetest.Expected{States: 51, Steps: 80, Runs: 30, Paths: 167})
	fixturetest.Graph(t, FailedWrite, fixturetest.Expected{States: 26, Steps: 41, Runs: 16, Paths: 44})
	fixturetest.Graph(t, Join, fixturetest.Expected{States: 36, Steps: 57, Runs: 23, Paths: 66})
	fixturetest.Graph(t, Observe, fixturetest.Expected{States: 21, Steps: 32, Runs: 13, Paths: 27})
	fixturetest.SharedGraph(t, Read, fixturetest.Expected{States: 68, Steps: 141, Runs: 74, Paths: 672})
	fixturetest.SharedGraph(t, Windows, fixturetest.Expected{States: 51, Steps: 80, Runs: 30, Paths: 167})
	fixturetest.SharedGraph(t, FailedWrite, fixturetest.Expected{States: 26, Steps: 41, Runs: 16, Paths: 44})
	fixturetest.SharedGraph(t, Join, fixturetest.Expected{States: 36, Steps: 57, Runs: 23, Paths: 66})
	fixturetest.SharedGraph(t, Plain, fixturetest.Expected{States: 30, Steps: 42, Runs: 14, Paths: 24})
	fixturetest.SharedGraph(t, Observe, fixturetest.Expected{States: 36, Steps: 57, Runs: 23, Paths: 58})
	fixturetest.SharedGraph(t, Condition, fixturetest.Expected{States: 15, Steps: 24, Runs: 10, Paths: 20})
	fixturetest.SharedGraph(t, TryShared, fixturetest.Expected{States: 47, Steps: 72, Runs: 27, Paths: 118})
	fixturetest.SharedGraph(t, TryWhileRead, fixturetest.Expected{States: 46, Steps: 71, Runs: 27, Paths: 141})
	fixturetest.SharedGraph(t, MustHold, fixturetest.Expected{States: 5, Steps: 5, Runs: 1, Paths: 1})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, ReaderCondition)
	fixturetest.RequireSnapshot(t, Unchecked, FailureBranch, DeferredFailure, WrongMode, WrongReceiver, AfterJoin, Duplicate, Loop, Stale, Consumed, Transfer, Symmetric)
}

func TestSharedDiagnostics(t *testing.T) {
	fixturetest.SharedRejectAtSource(t, ReaderCondition)
	fixturetest.RequireShared(t, Unchecked, Stale, DeferredFailure, WrongMode)
}
