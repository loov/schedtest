package schedtest

import (
	"testing"

	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
)

const laneDir = "internal/compilertest/lanes"

func partitions(states, steps, reduced, edges int) machineChecks {
	return machineChecks{lanes: &fixtureargs.Lanes{States: states, Steps: steps, Reduced: reduced, Edges: edges, RejectedSwap: -1}}
}

func TestFixedLane(t *testing.T) {
	// The model first tries swapping workers and restarts when the reader
	// saves a pointer. The overlay pins them at entry.
	kept := partitions(11, 20, 11, 20)
	kept.graph = graphCheck(11, 20, 10, 12, 0)
	kept.skipLaneCompare = true
	slot := partitions(18, 28, 10, 14)
	sum := partitions(155, 370, 90, 195)
	failure := func(schedules ...string) machineChecks {
		return machineChecks{replay: &fixtureargs.Replay{Schedules: schedules}}
	}
	conflict := failure("0,0.1,1,1,1,2,2,0,2")
	runModelProbes(t, []modelProbe{
		{"KeptAddress", "TestLaneReferences", "other actor", kept},
		{"Slot", "TestLanesIndexUses", "slot", slot},
		{"Converted", "TestLanesIndexUses", "slot by plain number", slot},
		{"Sliced", "TestLanesIndexUses", "slot by slice", slot},
		{"Checked", "TestLanesIndexUses", "slot after a check", slot},
		{"TestLaneMutexKey", "TestLaneMutexKey", "", partitions(215, 540, 55, 105)},
		{"TestOperandOrderLanes", "TestOperandOrderLanes", "own", partitions(143, 352, 81, 184)},
		{"TestLaneWalkMatchesPersistentStates", "TestLaneWalkMatchesPersistentStates", "", partitions(211, 350, 112, 175)},
		{"TestIndependentEntry", "TestIndependentEntry", "", partitions(26, 54, 9, 12)},
		{"TestCachedWalk", "TestCachedWalk", "", partitions(624, 2000, 69, 140)},
		{"TestInferLanes", "inferIndependentLanes", "", partitions(8, 12, 5, 6)},
		{"TestEntryDependency", "TestEntryDependency", "", failure("0,0,1,1", "1,1,0,0")},
		{"TestLaneReadConflict", "TestLaneReadConflict", "", failure("0,0,3,3,0", "2,2,3,3,2")},
		{"KeptSum", "TestLaneKept", "sum", sum},
		{"KeptSumHelper", "TestLaneKept", "sum in a function", sum},
		{"KeptBoth", "TestLaneKept", "both", sum},
		{"KeptGlobal", "TestLaneKept", "package variable", failure("0,0.1,1,1,1,2,2,0,2,2")},
		{"KeptResult", "TestLaneKept", "result", conflict},
		{"KeptPointer", "TestLaneKept", "result by pointer", conflict},
		{"KeptMerge", "TestLaneKept", "merge", conflict},
		{"KeptBranch", "TestLaneKept", "branch", conflict},
		{"KeptOrder", "TestLaneKept", "order", conflict},
		{"KeptDifference", "TestLaneKept", "difference", conflict},
	})
}

func TestFixedLaneAlias(t *testing.T) {
	slot := partitions(18, 28, 10, 14)
	runModelProbes(t, []modelProbe{
		{"SlotByPointer", "TestLanesIndexUses", "slot by pointer", slot},
		{"SlotByStruct", "TestLanesIndexUses", "slot by struct", slot},
	})
}

func TestFixedLaneOrdered(t *testing.T) {
	// The first worker chooses one, then the second finishes
	// with zero. The first writes after the scan but before the
	// reader checks the result. Moving the write before the scan
	// must prevent the panic.
	order := machineChecks{replay: &fixtureargs.Replay{
		Passing:   []string{"0,0.1,1,1,1,0,2,2,2"},
		Schedules: []string{"0,0.1,1,1,1,2,2,0,2"},
	}}
	runModelProbes(t, []modelProbe{
		{"Half", "TestLaneKept", "half", order},
		{"SkippedSlot", "TestLaneKept", "skipped slot", order},
		{"DigitsGlobal", "TestLaneKept", "digits in memory", order},
		{"PositionFlag", "TestLaneKept", "flag of a position", order},
		{"CountAtPosition", "TestLaneKept", "count at a position", order},
		{"Bits", "TestLaneKept", "bits", order},
		{"Digits", "TestLaneKept", "digits", order},
		{"Even", "TestLaneKept", "even", order},
		{"Position", "TestLaneKept", "position", order},
		{"CountUntil", "TestLaneKept", "count until", order},
	})
}

func TestFixedLanePeer(t *testing.T) {
	peer := partitions(8, 12, 6, 8)
	slot := partitions(18, 28, 10, 14)
	runModelProbes(t, []modelProbe{
		{"Pointer", "TestLaneOther", "pointer", peer},
		{"Index", "TestLaneOther", "index", peer},
		{"Difference", "TestLanesIndexUses", "other slot", slot},
		{"Remainder", "TestLanesIndexUses", "other slot by remainder", slot},
	})
}

func TestFixedLaneRange(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"Count", "TestLaneKept", "count", partitions(155, 370, 90, 195)},
		{"Any", "TestLaneKept", "any", partitions(154, 369, 89, 194)},
		{"Largest", "TestLaneKept", "largest", partitions(154, 369, 89, 194)},
		{"LargestGlobal", "TestLaneKept", "largest in memory", partitions(165, 379, 95, 199)},
	})
}
