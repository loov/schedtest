package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestFixedLane(t *testing.T) {
	const lanes = laneDir
	pkg := fixturePackage(lanes)
	t.Run("SharedMemory", func(t *testing.T) {
		runGoTests(t, lanes, "TestLaneShared")
	})
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, lanes, "TestCaseLaneCallback", "TestCaseLaneTransfer")
	})
	for _, name := range []string{"WrongColumn", "Expose", "ViaPointer", "IndexBranch", "SliceCapacity", "SliceEnd", "SliceLeak", "SliceOpen", "InferredCallback"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "callback.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	for _, name := range []string{"Check", "Mutable", "Rebind", "Escaping", "Pointer", "Alias", "Conditional", "Reversed", "Outside", "Generic", "Captured", "Partial"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	for _, name := range []string{"FieldPointer", "FieldHelper", "FieldObserver", "FieldClosure", "OtherField", "PointerRecord", "WholeRecord", "Undeclared", "CheckedRecord", "WrongUnlock", "Relock", "Unbalanced", "ConditionalLock", "LockEscape", "DeferredLock", "TryLock"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "records.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("MultipleClosers", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg(t).Func("MultipleClosers")); err == nil || !strings.Contains(err.Error(), "channels.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	for _, name := range []string{"Changed", "DifferentType", "ReusedLiteral"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "compare.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	check := func(t *testing.T, dir string, fn *ssa.Function, states, steps, reduced, edges int, drop bool) {
		t.Helper()
		swap := -1
		if dir == lanes && fn == pkg(t).Func("LateReader") {
			swap = 0
		}
		runMachineChecks(t, dir, fn, fixedWithCrosscheck(t, fn, 0, swap), laneCheck(states, steps, reduced, edges, swap, drop, true))
	}
	modelPkg := fixturePackage(modelDir)
	t.Run("KeptAddress", func(t *testing.T) {
		fn := fixtureSetup(t, modelPkg(t).Func("TestLaneReferences"), "other actor")
		// The model first tries swapping workers and restarts when
		// the reader saves a pointer. The overlay pins them at entry.
		runMachineChecks(t, modelDir, fn, fixedWithModel(t, fn),
			laneCheck(11, 20, 11, 20, -1, false, false),
			graphCheck("machineSSA", 11, 20, 10, 12, 0))
	})
	for name, row := range map[string]string{"Slot": "slot", "Converted": "slot by plain number", "Sliced": "slot by slice", "Checked": "slot after a check"} {
		t.Run(name, func(t *testing.T) {
			check(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLanesIndexUses"), row), 18, 28, 10, 14, false)
		})
	}
	for _, tc := range []struct {
		dir, name                     string
		states, steps, reduced, edges int
	}{
		{lanes, "LateReader", 9, 15, 9, 15},
		{lanes, "Two", 8, 12, 5, 6},
		{lanes, "Callback", 35, 60, 20, 30},
		{"internal/ssac/testdata/helperflow", "Lanes", 3, 4, 2, 2},
		{lanes, "Collect", 1124, 4000, 125, 280},
		{lanes, "CallbackCollect", 1124, 4000, 125, 280},
		{lanes, "LockedCollect", 1124, 4000, 125, 280},
		{lanes, "PrivateLock", 15, 24, 9, 12},
		{lanes, "NestedLocks", 23, 36, 13, 18},
		{modelDir, "TestLaneMutexKey", 215, 540, 55, 105},
		{lanes, "Records", 143, 264, 77, 132},
		{lanes, "InitialFields", 8, 12, 8, 12},
		{lanes, "InferredFields", 15, 24, 9, 12},
		{lanes, "FieldGroup", 35, 60, 20, 30},
		{lanes, "Receive", 39, 80, 23, 44},
		{lanes, "Send", 124, 274, 73, 145},
		{lanes, "Rendezvous", 31, 56, 17, 30},
		{lanes, "Select", 79, 144, 41, 75},
		{lanes, "CloseAfterSend", 35, 70, 21, 39},
		{lanes, "Compared", 48, 126, 27, 63},
		{lanes, "ComparedLoop", 48, 98, 27, 49},
		{modelDir, "TestOperandOrderLanes", 143, 352, 81, 184},
		{lanes, "Pairs", 143, 264, 77, 132},
		{lanes, "Shapes", 63, 144, 35, 75},
		{lanes, "Offset", 37, 53, 22, 28},
		{lanes, "Group", 26, 54, 9, 12},
		{"internal/ssac/testdata/setupcase", "Symmetric", 3, 4, 2, 2},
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
			case lanes:
				p = pkg(t)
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
			// Compared drops the literal after testing it. The model
			// retains its contents at the next Step.
			check(t, tc.dir, fn, tc.states, tc.steps, tc.reduced, tc.edges, tc.name == "Compared")
		})
	}
	failure := func(t *testing.T, dir string, fn *ssa.Function, schedules ...string) {
		t.Helper()
		checkLaneReplay(t, dir, fn, nil, schedules...)
	}
	t.Run("PeerWrite", func(t *testing.T) { failure(t, lanes, pkg(t).Func("PeerWrite"), "0,0,0", "1,1.1,1") })
	t.Run("TestEntryDependency", func(t *testing.T) {
		failure(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestEntryDependency"), ""), "0,0,1,1", "1,1,0,0")
	})
	t.Run("TestLaneReadConflict", func(t *testing.T) {
		failure(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLaneReadConflict"), ""), "0,0,3,3,0", "2,2,3,3,2")
	})
	// Receive directly, collect a delivery, then have the sender
	// choose the second of two waiting workers.
	t.Run("HandoffPanic", func(t *testing.T) { failure(t, lanes, pkg(t).Func("HandoffPanic"), "2,1,1", "0,2,2,0", "0,1,2,2.1,1") })
	t.Run("Observer", func(t *testing.T) { failure(t, lanes, pkg(t).Func("Observer"), "0,2", "1,0,2") })
	for row, name := range map[string]string{"sum": "KeptSum", "sum in a function": "KeptSumHelper", "both": "KeptBoth"} {
		t.Run(name, func(t *testing.T) {
			check(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLaneKept"), row), 155, 370, 90, 195, false)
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

const laneDir = "internal/ssac/testdata/lanes"

func TestFixedLanePlan(t *testing.T) {
	pkg := fixturePackage(laneDir)
	for _, tc := range []struct{ name, label string }{
		{"Collect", "add"},
		{"CallbackCollect", "add"},
		{"LockedCollect", "lock"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, err := compileFixedSetup(pkg(t).Func(tc.name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nconst addLabelSSA = %q\n", tc.label)
			checkFixedFixture(t, laneDir, "_checks/lane_plan.go", code)
		})
	}
}

func TestFixedLaneAlias(t *testing.T) {
	pkg := fixturePackage(laneDir)
	t.Run("SharedMemory", func(t *testing.T) {
		runGoTests(t, laneDir, "TestSharedAliases")
	})
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, laneDir, "TestCaseAliases")
	})
	for _, name := range []string{"ChangedIndex", "ChangedField", "ExposedField", "EscapingField", "WrongElement", "SideEffect", "LoopIndex", "ClosedIndex", "BeforeIndex", "AfterCopy"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "alias.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	for _, name := range []string{"IndirectIndex", "CopiedSlot"} {
		t.Run(name, func(t *testing.T) { checkFixedLanePartitions(t, laneDir, pkg(t).Func(name), 35, 60, 20, 30) })
	}
	modelPkg := fixturePackage(modelDir)
	for name, row := range map[string]string{"SlotByPointer": "slot by pointer", "SlotByStruct": "slot by struct"} {
		t.Run(name, func(t *testing.T) {
			checkFixedLanePartitions(t, modelDir, fixtureSetup(t, modelPkg(t).Func("TestLanesIndexUses"), row), 18, 28, 10, 14)
		})
	}
}

func checkFixedLanePartitions(t *testing.T, dir string, fn *ssa.Function, states, steps, reduced, edges int) {
	t.Helper()
	runMachineChecks(t, dir, fn, fixedWithModel(t, fn), laneCheck(states, steps, reduced, edges, -1, false, true))
}

func laneCheck(states, steps, reduced, edges, swap int, drop, compare bool) machineCheck {
	params := fmt.Sprintf("States:%d,Steps:%d,Reduced:%d,Edges:%d,RejectedSwap:%d,DropLiteral:%t,SwapIndex:st.RejectedSwap,EntryLabel:st.EntryLabel", states, steps, reduced, edges, swap, drop)
	return machineCheck{"Lanes", "machineSSA", params, compare}
}

func checkLaneReplay(t *testing.T, dir string, fn *ssa.Function, passing []string, schedules ...string) {
	t.Helper()
	params := fmt.Sprintf("Passing:%#v,Schedules:%#v", passing, schedules)
	runMachineChecks(t, dir, fn, fixedWithModel(t, fn), machineCheck{"Replay", "machineSSA", params, true})
}

func TestFixedLaneObserver(t *testing.T) {
	pkg := fixturePackage(observerDir)
	t.Run("SharedMemory", func(t *testing.T) {
		runGoTests(t, observerDir, "TestSharedGraph", "TestShared")
	})
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, observerDir, "TestCaseObserver")
	})
	for _, name := range []string{"Write", "CallbackWrite", "Escape", "Dynamic", "Rebind", "Alias", "Inferred", "Outside", "MutatingRange", "ShiftedRange"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") && !strings.Contains(err.Error(), "sum.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}

	for _, tc := range []struct {
		name                                             string
		states, steps, runs, paths, reduced, edges, swap int
	}{
		{"Direct", 13, 25, 13, 16, 13, 25, 0},
		{"Callback", 13, 25, 13, 16, 13, 25, 1},
		{"Sum", 15, 31, 17, 20, 11, 20, -1},
		{"SumThree", 35, 94, 60, 120, 17, 36, -1},
		{"RangeSum", 35, 94, 60, 120, 17, 36, -1},
		{"RepeatedRange", 23, 50, 28, 66, 17, 33, -1},
		{"ReverseSum", 15, 31, 17, 20, 11, 20, -1},
		{"MixedSum", 16, 36, 21, 24, 16, 36, 0},
		{"RepeatedSum", 13, 27, 15, 20, 13, 27, 1},
		{"PausedSum", 21, 42, 22, 35, 21, 42, 0},
		{"ExtraSum", 16, 36, 21, 24, 16, 36, 1},
		{"ReusedLoad", 16, 36, 21, 24, 16, 36, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg(t).Func(tc.name)
			runMachineChecks(t, observerDir, fn, fixedWithCrosscheck(t, fn, 0, tc.swap),
				laneCheck(tc.states, tc.steps, tc.reduced, tc.edges, tc.swap, false, true),
				graphCheck("machineSSA", tc.states, tc.steps, tc.runs, tc.paths, 0))
		})
	}
}

func TestFixedLaneOrdered(t *testing.T) {
	pkg := fixturePackage(observerDir)
	for _, name := range []string{"ChangedStride", "PastEnd", "PauseInsideScan", "SavedAddress", "WriteThroughAlias"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "ordered.go:") && !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	for _, tc := range []struct {
		name                                             string
		states, steps, runs, paths, reduced, edges, swap int
	}{
		{"OrderedRead", 69, 203, 135, 330, 69, 203, 1},
		{"ContinuePaths", 27, 68, 42, 100, 27, 68, 0},
		{"FirstIndex", 13, 25, 13, 14, 13, 25, 1},
		{"SkipRange", 13, 25, 13, 16, 13, 25, 1},
		// Counting records depends on order in general. With only
		// zeros and ones here, swapping the workers still passes.
		{"CountRecords", 14, 28, 15, 18, 14, 28, -1},
		{"ByTwo", 15, 36, 22, 28, 11, 24, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg(t).Func(tc.name)
			runMachineChecks(t, observerDir, fn, fixedWithCrosscheck(t, fn, 0, tc.swap),
				laneCheck(tc.states, tc.steps, tc.reduced, tc.edges, tc.swap, false, true),
				graphCheck("machineSSA", tc.states, tc.steps, tc.runs, tc.paths, 0))
		})
	}
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, observerDir, "TestCaseOrderedRead")
	})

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
	pkg := fixturePackage(laneDir)
	t.Run("Boundary", func(t *testing.T) {
		runGoTests(t, laneDir, "TestSharedPeers", "TestCasePeers", "TestSharedWritePeers", "TestCaseWritePeers")
	})
	for _, name := range []string{"PeerLeakWrite", "PeerAddress", "PeerLeak", "PeerFour"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "peer.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("PeerOffset", func(t *testing.T) {
		fn := pkg(t).Func("PeerOffset")
		runMachineChecks(t, laneDir, fn, fixedWithModel(t, fn),
			laneCheck(47, 112, 25, 57, -1, false, true),
			graphCheck("machineSSA", 47, 112, 66, 280, 0))
	})
	for _, name := range []string{"PeerColumns", "PeerPointer"} {
		t.Run(name, func(t *testing.T) { checkFixedLanePartitions(t, laneDir, pkg(t).Func(name), 24, 50, 14, 25) })
	}
	for _, tc := range []struct {
		name                          string
		states, steps, reduced, edges int
	}{
		{"Other", 3, 4, 2, 2},
		{"PeerLoop", 15, 24, 9, 12},
		{"PeerMixed", 61, 123, 37, 73},
		{"PeerIncrement", 35, 60, 20, 30},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedLanePartitions(t, laneDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.reduced, tc.edges)
		})
	}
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
	t.Run("CountZero", func(t *testing.T) {
		fn := pkg(t).Func("CountZero")
		runMachineChecks(t, observerDir, fn, fixedWithModel(t, fn),
			laneCheck(15, 37, 11, 24, -1, false, true),
			graphCheck("machineSSA", 15, 37, 23, 28, 0))
	})
	t.Run("Run", func(t *testing.T) { runGoTests(t, observerDir, "TestCaseRange") })
	for _, name := range []string{"VariableShift", "VariableDivisor", "CrossColumn", "LockInScan", "OtherGlobal"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), ".go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
