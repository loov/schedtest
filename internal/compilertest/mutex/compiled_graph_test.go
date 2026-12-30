package mutex

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestCompiledGraphs(t *testing.T) {
	fixturetest.Graph(t, Try, fixturetest.Expected{States: 3, Steps: 3, Runs: 1, Paths: 1})
	fixturetest.Graph(t, Counter, fixturetest.Expected{States: 53, Steps: 99, Runs: 47, Paths: 168})
	fixturetest.Graph(t, MethodCounter, fixturetest.Expected{States: 53, Steps: 99, Runs: 47, Paths: 168})
	fixturetest.Graph(t, LoopCounter, fixturetest.Expected{States: 53, Steps: 99, Runs: 47, Paths: 168})
	fixturetest.Graph(t, Reset, fixturetest.Expected{States: 59, Steps: 139, Runs: 83, Paths: 630})
	fixturetest.Graph(t, Split, fixturetest.Expected{States: 6, Steps: 6, Runs: 2, Paths: 2})
	fixturetest.Graph(t, Deferred, fixturetest.Expected{States: 30, Steps: 44, Runs: 17, Paths: 40})
	fixturetest.Graph(t, Slots, fixturetest.Expected{States: 17, Steps: 33, Runs: 17, Paths: 30})
	fixturetest.Graph(t, SelectWait, fixturetest.Expected{States: 16, Steps: 22, Runs: 7, Paths: 8})
	fixturetest.Graph(t, MethodWait, fixturetest.Expected{States: 12, Steps: 17, Runs: 6, Paths: 7})
	fixturetest.Graph(t, CondGap, fixturetest.Expected{States: 20, Steps: 28, Runs: 9, Paths: 10})
	fixturetest.Graph(t, SignalGap, fixturetest.Expected{States: 16, Steps: 23, Runs: 8, Paths: 9})
	fixturetest.Graph(t, Signals, fixturetest.Expected{States: 52, Steps: 98, Runs: 47, Paths: 280})
	fixturetest.Graph(t, Broadcast, fixturetest.Expected{States: 33, Steps: 66, Runs: 34, Paths: 156})
	fixturetest.Graph(t, Recheck, fixturetest.Expected{States: 17, Steps: 25, Runs: 9, Paths: 14})
	fixturetest.Graph(t, LockerWait, fixturetest.Expected{States: 9, Steps: 13, Runs: 5, Paths: 6})
	fixturetest.Graph(t, FieldLockerWait, fixturetest.Expected{States: 33, Steps: 66, Runs: 34, Paths: 156})
	fixturetest.Graph(t, RWCond, fixturetest.Expected{States: 2, Steps: 2, Runs: 1, Paths: 1})
	fixturetest.Graph(t, MixedCondLocks, fixturetest.Expected{States: 16, Steps: 23, Runs: 8, Paths: 11})
	fixturetest.Graph(t, RWReady, fixturetest.Expected{States: 66, Steps: 122, Runs: 57, Paths: 326})
	fixturetest.Graph(t, ReaderReady, fixturetest.Expected{States: 42, Steps: 82, Runs: 41, Paths: 318})
	fixturetest.Graph(t, Distinct, fixturetest.Expected{States: 38, Steps: 77, Runs: 40, Paths: 168})
	fixturetest.Graph(t, FreshLoop, fixturetest.Expected{States: 8, Steps: 12, Runs: 5, Paths: 6})
	fixturetest.Graph(t, FieldWait, fixturetest.Expected{States: 33, Steps: 66, Runs: 34, Paths: 156})
	fixturetest.Graph(t, FieldNoise, fixturetest.Expected{States: 38, Steps: 77, Runs: 40, Paths: 168})
	fixturetest.Graph(t, Drain, fixturetest.Expected{States: 19, Steps: 28, Runs: 10, Paths: 26})
	fixturetest.SharedGraph(t, SelectWait, fixturetest.Expected{States: 56, Steps: 82, Runs: 27, Paths: 128})
	fixturetest.SharedGraph(t, MethodWait, fixturetest.Expected{States: 30, Steps: 42, Runs: 13, Paths: 14})
	fixturetest.SharedGraph(t, CondGap, fixturetest.Expected{States: 25, Steps: 35, Runs: 11, Paths: 12})
	fixturetest.SharedGraph(t, SignalGap, fixturetest.Expected{States: 29, Steps: 41, Runs: 13, Paths: 14})
	fixturetest.SharedGraph(t, Signals, fixturetest.Expected{States: 132, Steps: 230, Runs: 99, Paths: 0})
	fixturetest.SharedGraph(t, Broadcast, fixturetest.Expected{States: 104, Steps: 187, Runs: 84, Paths: 0})
	fixturetest.SharedGraph(t, FieldWait, fixturetest.Expected{States: 210, Steps: 438, Runs: 229, Paths: 0})
	fixturetest.SharedGraph(t, Distinct, fixturetest.Expected{States: 107, Steps: 225, Runs: 119, Paths: 0})
	fixturetest.SharedGraph(t, Drain, fixturetest.Expected{States: 106, Steps: 130, Runs: 25, Paths: 0})
	fixturetest.SharedGraph(t, LockerWait, fixturetest.Expected{States: 63, Steps: 103, Runs: 41, Paths: 340})
	fixturetest.SharedGraph(t, RWReady, fixturetest.Expected{States: 157, Steps: 305, Runs: 149, Paths: 0})
	fixturetest.SharedGraph(t, ReaderReady, fixturetest.Expected{States: 458, Steps: 1050, Runs: 593, Paths: 0})
	fixturetest.SharedGraph(t, Recheck, fixturetest.Expected{States: 41, Steps: 62, Runs: 22, Paths: 85})
	fixturetest.SharedGraph(t, MixedCondLocks, fixturetest.Expected{States: 63, Steps: 103, Runs: 41, Paths: 460})
	fixturetest.SharedGraph(t, FieldLockerWait, fixturetest.Expected{States: 349, Steps: 770, Runs: 422, Paths: 0})
}

func TestSnapshotDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, OtherDefer)
	fixturetest.RequireSnapshot(t, Conditional, Foreign, Double, Lookalike, TwiceDeferred)
}

func TestConditionDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, RebindCond, ReplaceSignal, ChangeLocker, UnboundField, ReboundField, AssignFieldInActor)
	fixturetest.RequireSnapshot(t, LostLock, MixedGap, LoopCondAlias, DoubleUnlock, UnlockedWait, ConditionalWait, CondAlias, DifferentLock, WaitWriterWithReadLock, WaitReaderWithWriteLock, FieldWrongMutex)
}

func TestSharedConditionDiagnostics(t *testing.T) {
	fixturetest.SharedRejectAtSource(t, ReplaceSignal, ChangeLocker, AssignFieldInActor, RebindCond)
	fixturetest.RequireShared(t, WaitWriterWithReadLock, WaitReaderWithWriteLock)
}

func TestFrameGraphs(t *testing.T) {
	fixturetest.Graph(t, DeferredAcquire, fixturetest.Expected{States: 4, Steps: 5, Runs: 2, Paths: 2})
}
