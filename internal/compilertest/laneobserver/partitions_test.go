package laneobserver

import (
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest"
)

func TestLanePartitions(t *testing.T) {
	fixturetest.LaneGraph(t, Direct, fixturetest.Partition{States: 13, Steps: 25, Reduced: 13, Edges: 25, RejectedSwap: 0, Runs: 13, Paths: 16})
	fixturetest.LaneGraph(t, Callback, fixturetest.Partition{States: 13, Steps: 25, Reduced: 13, Edges: 25, RejectedSwap: 1, Runs: 13, Paths: 16})
	fixturetest.LaneGraph(t, Sum, fixturetest.Partition{States: 15, Steps: 31, Reduced: 11, Edges: 20, RejectedSwap: -1, Runs: 17, Paths: 20})
	fixturetest.LaneGraph(t, SumThree, fixturetest.Partition{States: 35, Steps: 94, Reduced: 17, Edges: 36, RejectedSwap: -1, Runs: 60, Paths: 120})
	fixturetest.LaneGraph(t, RangeSum, fixturetest.Partition{States: 35, Steps: 94, Reduced: 17, Edges: 36, RejectedSwap: -1, Runs: 60, Paths: 120})
	fixturetest.LaneGraph(t, RepeatedRange, fixturetest.Partition{States: 23, Steps: 50, Reduced: 17, Edges: 33, RejectedSwap: -1, Runs: 28, Paths: 66})
	fixturetest.LaneGraph(t, ReverseSum, fixturetest.Partition{States: 15, Steps: 31, Reduced: 11, Edges: 20, RejectedSwap: -1, Runs: 17, Paths: 20})
	fixturetest.LaneGraph(t, MixedSum, fixturetest.Partition{States: 16, Steps: 36, Reduced: 16, Edges: 36, RejectedSwap: 0, Runs: 21, Paths: 24})
	fixturetest.LaneGraph(t, RepeatedSum, fixturetest.Partition{States: 13, Steps: 27, Reduced: 13, Edges: 27, RejectedSwap: 1, Runs: 15, Paths: 20})
	fixturetest.LaneGraph(t, PausedSum, fixturetest.Partition{States: 21, Steps: 42, Reduced: 21, Edges: 42, RejectedSwap: 0, Runs: 22, Paths: 35})
	fixturetest.LaneGraph(t, ExtraSum, fixturetest.Partition{States: 16, Steps: 36, Reduced: 16, Edges: 36, RejectedSwap: 1, Runs: 21, Paths: 24})
	fixturetest.LaneGraph(t, ReusedLoad, fixturetest.Partition{States: 16, Steps: 36, Reduced: 16, Edges: 36, RejectedSwap: 1, Runs: 21, Paths: 24})
	fixturetest.LaneGraph(t, OrderedRead, fixturetest.Partition{States: 69, Steps: 203, Reduced: 69, Edges: 203, RejectedSwap: 1, Runs: 135, Paths: 330})
	fixturetest.LaneGraph(t, ContinuePaths, fixturetest.Partition{States: 27, Steps: 68, Reduced: 27, Edges: 68, RejectedSwap: 0, Runs: 42, Paths: 100})
	fixturetest.LaneGraph(t, FirstIndex, fixturetest.Partition{States: 13, Steps: 25, Reduced: 13, Edges: 25, RejectedSwap: 1, Runs: 13, Paths: 14})
	fixturetest.LaneGraph(t, SkipRange, fixturetest.Partition{States: 13, Steps: 25, Reduced: 13, Edges: 25, RejectedSwap: 1, Runs: 13, Paths: 16})
	// Counting depends on order in general. With just zeros and ones, swapping workers is valid.
	fixturetest.LaneGraph(t, CountRecords, fixturetest.Partition{States: 14, Steps: 28, Reduced: 14, Edges: 28, RejectedSwap: -1, Runs: 15, Paths: 18})
	fixturetest.LaneGraph(t, ByTwo, fixturetest.Partition{States: 15, Steps: 36, Reduced: 11, Edges: 24, RejectedSwap: -1, Runs: 22, Paths: 28})
	fixturetest.LaneGraph(t, CountZero, fixturetest.Partition{States: 15, Steps: 37, Reduced: 11, Edges: 24, RejectedSwap: -1, Runs: 23, Paths: 28})
}

func TestObserverDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, Write, CallbackWrite, Escape, Dynamic, Rebind, Alias, Inferred, Outside, MutatingRange, ShiftedRange)
	fixturetest.RejectAtSource(t, ChangedStride, PastEnd, PauseInsideScan, SavedAddress, WriteThroughAlias)
	fixturetest.RejectAtSource(t, VariableShift, VariableDivisor, CrossColumn, LockInScan, OtherGlobal)
}

func TestFixedDiagnostics(t *testing.T) {
	fixturetest.RejectAtSource(t, RangeBudget, ScanBudget)

	for _, setup := range []fixturetest.Setup{RangeBudget, ScanBudget} {
		if reason := fixturetest.Reject(t, setup); !strings.Contains(reason, "instruction budget") {
			t.Errorf("missing budget diagnostic: %s", reason)
		}
	}
	fixturetest.RequireFixed(t, MultipleContinues)
}
