package schedtest

import (
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/fixturetest/fixtureargs"
	"golang.org/x/tools/go/ssa"
)

func TestFixedLane(t *testing.T) {
	modelPkg := fixturePackage(modelDir)
	t.Run("KeptAddress", func(t *testing.T) {
		fn := fixtureSetup(t, modelPkg(t).Func("TestLaneReferences"), "other actor")
		// The model first tries swapping workers and restarts when
		// the reader saves a pointer. The overlay pins them at entry.
		runMachineChecks(t, modelDir, fn, fixedWithModel(t, fn), machineChecks{
			lanes:           laneCheck(11, 20, 11, 20, -1, false),
			graph:           graphCheck(11, 20, 10, 12, 0),
			skipLaneCompare: true,
		})
	})
	for name, row := range map[string]string{"Slot": "slot", "Converted": "slot by plain number", "Sliced": "slot by slice", "Checked": "slot after a check"} {
		t.Run(name, func(t *testing.T) {
			checkFixedLanePartitions(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLanesIndexUses"), row), 18, 28, 10, 14)
		})
	}
	for _, tc := range []struct {
		dir, name                     string
		states, steps, reduced, edges int
	}{
		{"internal/compilertest/helperflow", "Lanes", 3, 4, 2, 2},
		{modelDir, "TestLaneMutexKey", 215, 540, 55, 105},
		{modelDir, "TestOperandOrderLanes", 143, 352, 81, 184},
		{"internal/compilertest/setupcase", "Symmetric", 3, 4, 2, 2},
		{modelDir, "TestInferLanes", 8, 12, 5, 6},
		{modelDir, "TestLaneWalkMatchesPersistentStates", 211, 350, 112, 175},
		{modelDir, "TestIndependentEntry", 26, 54, 9, 12},
		{modelDir, "TestCachedWalk", 624, 2000, 69, 140},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p *ssa.Package
			switch tc.dir {
			case modelDir:
				p = modelPkg(t)
			default:
				p = loadTestPackage(t, tc.dir)
			}
			fn := p.Func(tc.name)
			if tc.dir == modelDir {
				switch tc.name {
				case "TestInferLanes":
					fn = p.Func("inferIndependentLanes")
				case "TestOperandOrderLanes":
					fn = fixtureSetup(t, fn, "own")
				default:
					fn = fixtureSetup(t, fn, "")
				}
			}
			checkFixedLanePartitions(t, tc.dir, fn, tc.states, tc.steps, tc.reduced, tc.edges)
		})
	}
	failure := func(t *testing.T, dir string, fn *ssa.Function, schedules ...string) {
		t.Helper()
		checkLaneReplay(t, dir, fn, nil, schedules...)
	}
	t.Run("TestEntryDependency", func(t *testing.T) {
		failure(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestEntryDependency"), ""), "0,0,1,1", "1,1,0,0")
	})
	t.Run("TestLaneReadConflict", func(t *testing.T) {
		failure(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLaneReadConflict"), ""), "0,0,3,3,0", "2,2,3,3,2")
	})
	for row, name := range map[string]string{"sum": "KeptSum", "sum in a function": "KeptSumHelper", "both": "KeptBoth"} {
		t.Run(name, func(t *testing.T) {
			checkFixedLanePartitions(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLaneKept"), row), 155, 370, 90, 195)
		})
	}
	t.Run("KeptGlobal", func(t *testing.T) {
		failure(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLaneKept"), "package variable"), "0,0.1,1,1,1,2,2,0,2,2")
	})
	for row, name := range map[string]string{"result": "Result", "result by pointer": "Pointer", "merge": "Merge", "branch": "Branch", "order": "Order", "difference": "Difference"} {
		t.Run("Kept"+name, func(t *testing.T) {
			failure(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLaneKept"), row), "0,0.1,1,1,1,2,2,0,2")
		})
	}
}

const laneDir = "internal/compilertest/lanes"

func TestFixedLaneAlias(t *testing.T) {
	modelPkg := fixturePackage(modelDir)
	for name, row := range map[string]string{"SlotByPointer": "slot by pointer", "SlotByStruct": "slot by struct"} {
		t.Run(name, func(t *testing.T) {
			checkFixedLanePartitions(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLanesIndexUses"), row), 18, 28, 10, 14)
		})
	}
}

func checkFixedLanePartitions(t *testing.T, dir string, fn *ssa.Function, states, steps, reduced, edges int) {
	t.Helper()
	runMachineChecks(t, dir, fn, fixedWithModel(t, fn), machineChecks{lanes: laneCheck(states, steps, reduced, edges, -1, false)})
}

func laneCheck(states, steps, reduced, edges, swap int, drop bool) *fixtureargs.Lanes {
	return &fixtureargs.Lanes{States: states, Steps: steps, Reduced: reduced, Edges: edges, RejectedSwap: swap, DropLiteral: drop}
}

func checkLaneReplay(t *testing.T, dir string, fn *ssa.Function, passing []string, schedules ...string) {
	t.Helper()
	runMachineChecks(t, dir, fn, fixedWithModel(t, fn), machineChecks{
		replay: &fixtureargs.Replay{Passing: passing, Schedules: schedules},
	})
}

func TestFixedLaneOrdered(t *testing.T) {
	modelPkg := fixturePackage(modelDir)
	// The first worker chooses one, then the second finishes
	// with zero. The first writes after the scan but before the
	// reader checks the result. Moving the write before the scan
	// must prevent the panic.
	for row, name := range map[string]string{"half": "Half", "skipped slot": "SkippedSlot", "digits in memory": "DigitsGlobal", "flag of a position": "PositionFlag", "count at a position": "CountAtPosition", "bits": "Bits", "digits": "Digits", "even": "Even", "position": "Position", "count until": "CountUntil"} {
		t.Run(name, func(t *testing.T) {
			fn := fixtureSetup(t, modelPkg(t).Func("TestLaneKept"), row)
			checkLaneReplay(t, modelDir, fn, []string{"0,0.1,1,1,1,0,2,2,2"}, "0,0.1,1,1,1,2,2,0,2")
		})
	}
}

func TestFixedLanePeer(t *testing.T) {
	modelPkg := fixturePackage(modelDir)
	for name, row := range map[string]string{"Pointer": "pointer", "Index": "index"} {
		t.Run(name, func(t *testing.T) {
			checkFixedLanePartitions(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLaneOther"), row), 8, 12, 6, 8)
		})
	}
	for name, row := range map[string]string{"Difference": "other slot", "Remainder": "other slot by remainder"} {
		t.Run(name, func(t *testing.T) {
			checkFixedLanePartitions(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLanesIndexUses"), row), 18, 28, 10, 14)
		})
	}
}

func TestFixedLaneRange(t *testing.T) {
	modelPkg := fixturePackage(modelDir)
	for _, tc := range []struct {
		name                          string
		row                           string
		states, steps, reduced, edges int
	}{
		{"Count", "count", 155, 370, 90, 195},
		{"Any", "any", 154, 369, 89, 194},
		{"Largest", "largest", 154, 369, 89, 194},
		{"LargestGlobal", "largest in memory", 165, 379, 95, 199},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, modelPkg(t).Func("TestLaneKept"), tc.row)
			checkFixedLanePartitions(t, modelDir, fn, tc.states, tc.steps, tc.reduced, tc.edges)
		})
	}

	pkg := fixturePackage(observerDir)
	for _, name := range []string{"RangeBudget", "ScanBudget"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), ".go:") || !strings.Contains(err.Error(), "instruction budget") {
				t.Fatalf("missing budget diagnostic: %v", err)
			}
		})
	}
	t.Run("MultipleContinues", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg(t).Func("MultipleContinues")); err != nil {
			t.Fatal(err)
		}
	})
}
