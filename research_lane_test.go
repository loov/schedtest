package schedtest

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestFixedLaneSSA(t *testing.T) {
	const lanes = laneDir
	const model = "internal/modeltest"
	pkg := studyPackage(t, lanes)
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, lanes, "go", "test", "-count=1", "-run", "^TestLaneShared$", ".") })
	t.Run("RunTest", func(t *testing.T) {
		studyRun(t, lanes, "go", "test", "-count=1", "-run", "^TestCaseLane(Callback|Transfer)$", ".")
	})
	for _, name := range []string{"WrongColumn", "Expose", "ViaPointer", "IndexBranch", "SliceCapacity", "SliceEnd", "SliceLeak", "SliceOpen", "InferredCallback"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "callback.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	for _, name := range []string{"Check", "Mutable", "Rebind", "Escaping", "Pointer", "Alias", "Conditional", "Reversed", "Outside", "Generic", "Captured", "Partial"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	for _, name := range []string{"FieldPointer", "FieldHelper", "FieldObserver", "FieldClosure", "OtherField", "PointerRecord", "WholeRecord", "Undeclared", "CheckedRecord", "WrongUnlock", "Relock", "Unbalanced", "ConditionalLock", "LockEscape", "DeferredLock", "TryLock"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "records.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("MultipleClosers", func(t *testing.T) {
		if _, err := studyFixed(pkg.Func("MultipleClosers")); err == nil || !strings.Contains(err.Error(), "channels.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	for _, name := range []string{"Changed", "DifferentType", "ReusedLiteral"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "compare.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	body, err := os.ReadFile("internal/ssac/testdata/fixed/lanes.txt")
	if err != nil {
		t.Fatal(err)
	}
	check := func(t *testing.T, dir string, fn *ssa.Function, states, steps, reduced, edges int, drop bool) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "lanes.go")
		studyWrite(t, path, append([]byte("package "+fn.Pkg.Pkg.Name()+"\n"), body...))
		code := fmt.Appendf(fixedWithModel(t, fn), "const statesSSA,stepsSSA,reducedSSA,edgesSSA=%d,%d,%d,%d\n", states, steps, reduced, edges)
		code = fmt.Appendf(code, "const dropLiteralSSA = %t\n", drop)
		if fn == pkg.Func("LateReader") {
			code = append(code, "func init(){rejectedSwapSSA=0}\n"...)
		}
		runFixedStudy(t, dir, path, code, true)
	}
	modelPkg := studyPackage(t, model)
	t.Run("KeptAddress", func(t *testing.T) {
		fn := modelPkg.Func("TestLaneReferences").AnonFuncs[10]
		checkFixedGraph(t, model, fn, 11, 20, 10, 12)
		// The model first tries swapping workers and restarts when
		// the reader saves a pointer. The overlay pins them at entry.
		path := filepath.Join(t.TempDir(), "lanes.go")
		studyWrite(t, path, append([]byte("package modeltest\n"), body...))
		code := append(fixedWithModel(t, fn), "const statesSSA,stepsSSA,reducedSSA,edgesSSA=11,20,11,20\nconst dropLiteralSSA=false\n"...)
		runFixedStudy(t, model, path, code, false)
	})
	indices := modelPkg.Func("TestLanesIndexUses").AnonFuncs
	for name, i := range map[string]int{"Slot": 7, "Converted": 30, "Sliced": 32, "Checked": 39} {
		t.Run(name, func(t *testing.T) { check(t, model, indices[i], 18, 28, 10, 14, false) })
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
		{model, "TestLaneMutexKey", 215, 540, 55, 105},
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
		{model, "TestOperandOrderLanes", 143, 352, 81, 184},
		{lanes, "Pairs", 143, 264, 77, 132},
		{lanes, "Shapes", 63, 144, 35, 75},
		{lanes, "Offset", 37, 53, 22, 28},
		{lanes, "Group", 26, 54, 9, 12},
		{"internal/ssac/testdata/setupcase", "Symmetric", 3, 4, 2, 2},
		{model, "TestInferLanes", 8, 12, 5, 6},
		{model, "TestLaneWalkMatchesPersistentStates", 211, 350, 112, 175},
		{model, "TestIndependentEntry", 26, 54, 9, 12},
		{model, "TestCachedWalk", 624, 2000, 69, 140},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := pkg
			switch tc.dir {
			case model:
				p = modelPkg
			case lanes:
			default:
				p = studyPackage(t, tc.dir)
			}
			fn := p.Func(tc.name)
			if tc.dir == model {
				fn = fn.AnonFuncs[0]
			}
			// Compared drops the literal after testing it. The model
			// retains its contents at the next Step.
			check(t, tc.dir, fn, tc.states, tc.steps, tc.reduced, tc.edges, tc.name == "Compared")
		})
	}
	replay, err := os.ReadFile("internal/ssac/testdata/fixed/lanereplay.txt")
	if err != nil {
		t.Fatal(err)
	}
	failure := func(name, dir string, fn *ssa.Function, schedules ...string) {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "replay.go")
			studyWrite(t, path, append([]byte("package "+fn.Pkg.Pkg.Name()+"\n"), replay...))
			code := fmt.Appendf(fixedWithModel(t, fn), "var schedulesSSA=%#v\n", schedules)
			runFixedStudy(t, dir, path, code, true)
		})
	}
	failure("PeerWrite", lanes, pkg.Func("PeerWrite"), "0,0,0", "1,1.1,1")
	failure("TestEntryDependency", model, modelPkg.Func("TestEntryDependency").AnonFuncs[0], "0,0,1,1", "1,1,0,0")
	failure("TestLaneReadConflict", model, modelPkg.Func("TestLaneReadConflict").AnonFuncs[0], "0,0,3,3,0", "2,2,3,3,2")
	// Receive directly, collect a delivery, then have the sender
	// choose the second of two waiting workers.
	failure("HandoffPanic", lanes, pkg.Func("HandoffPanic"), "2,1,1", "0,2,2,0", "0,1,2,2.1,1")
	failure("Observer", lanes, pkg.Func("Observer"), "0,2", "1,0,2")
	kept := modelPkg.Func("TestLaneKept").AnonFuncs
	for i, name := range map[int]string{32: "KeptSum", 37: "KeptSumHelper", 38: "KeptBoth"} {
		t.Run(name, func(t *testing.T) { check(t, model, kept[i], 155, 370, 90, 195, false) })
	}
	failure("KeptGlobal", model, kept[7], "0,0.1,1,1,1,2,2,0,2,2")
	for i, name := range map[int]string{0: "Result", 1: "Pointer", 3: "Merge", 4: "Branch", 5: "Order", 6: "Difference"} {
		failure("Kept"+name, model, kept[i], "0,0.1,1,1,1,2,2,0,2")
	}
}

const laneDir = "internal/ssac/testdata/lanes"

func TestFixedLanePlanSSA(t *testing.T) {
	pkg := studyPackage(t, laneDir)
	over := studyPlanOverlay(t, laneDir)
	dest, err := filepath.Abs(filepath.Join(laneDir, "compare_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := filepath.Abs("internal/ssac/testdata/fixed/laneplan.txt")
	if err != nil {
		t.Fatal(err)
	}
	over[dest] = fixture
	guardRunners(t, over)
	for _, tc := range []struct{ name, plan, state string }{
		{"Collect", "newCollectPlan", "collectPlanState"},
		{"CallbackCollect", "newCollectPlan", "collectPlanState"},
		{"LockedCollect", "newLockedPlan", "lockedPlanState"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, err := studyFixed(pkg.Func(tc.name))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "type referenceSSA=%s\nfunc planSSA()st.Machine[referenceSSA]{return %s().Machine}\n", tc.state, tc.plan)
			bin := studyBuild(t, laneDir, code, maps.Clone(over))
			studyRun(t, laneDir, bin, "-test.run=^(TestCompiled|TestEmptyCheck)$")
		})
	}
}
