package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedMutexSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/mutex"
	t.Run("SharedMemory", func(t *testing.T) { runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestMutexShared$", ".") })
	t.Run("Entry", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestCompiledEntry$", ".")
	})
	pkg := loadTestPackage(t, dir)
	t.Run("Try", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Try"), 3, 3, 1, 1) })
	t.Run("Counter", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Counter"), 53, 99, 47, 168) })
	t.Run("MethodCounter", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("MethodCounter"), 53, 99, 47, 168) })
	t.Run("LoopCounter", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("LoopCounter"), 53, 99, 47, 168) })
	t.Run("Reset", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Reset"), 59, 139, 83, 630) })
	t.Run("Split", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Split"), 6, 6, 2, 2) })
	t.Run("Deferred", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Deferred"), 30, 44, 17, 40) })
	t.Run("Slots", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Slots"), 17, 33, 17, 30) })
	t.Run("Cycle", func(t *testing.T) {
		fn := pkg.Func("Cycle")
		code, err := compileFixedSetup(fn)
		if err != nil {
			t.Fatal(err)
		}
		compareFixedStudy(t, dir, "cycle", code)
	})
	for _, name := range []string{"Conditional", "Foreign", "Double", "Lookalike", "TwiceDeferred", "OtherDefer"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

const mutexDir = "internal/ssac/testdata/mutex"

func TestFixedMutexPlanSSA(t *testing.T) {
	pkg := loadTestPackage(t, mutexDir)
	for _, tc := range []struct {
		name          string
		reset         bool
		states, steps int
	}{
		{"Counter", false, 53, 99},
		{"MethodCounter", false, 53, 99},
		{"LoopCounter", false, 53, 99},
		{"Reset", true, 59, 139},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, err := compileFixedSetup(pkg.Func(tc.name))
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "LoopCounter" {
				// A loop over identical registrations needs one shared body.
				code = append(code, "\nvar _ [3]frameSSA=worldSSA{}.Actors\n"...)
			}
			code = fmt.Appendf(code, "\nconst resetSSA,statesSSA,stepsSSA=%t,%d,%d\n", tc.reset, tc.states, tc.steps)
			checkFixedStudy(t, mutexDir, "mutexplan", code)
		})
	}
}

func TestFixedConditionSSA(t *testing.T) {
	pkg := loadTestPackage(t, mutexDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"SelectWait", 16, 22, 7, 8},
		{"MethodWait", 12, 17, 6, 7},
		{"CondGap", 20, 28, 9, 10},
		{"SignalGap", 16, 23, 8, 9},
		{"Signals", 52, 98, 47, 280},
		{"Broadcast", 33, 66, 34, 156},
		{"Recheck", 17, 25, 9, 14},
		{"LockerWait", 9, 13, 5, 6},
		{"FieldLockerWait", 33, 66, 34, 156},
		{"RWCond", 2, 2, 1, 1},
		{"MixedCondLocks", 16, 23, 8, 11},
		{"RWReady", 66, 122, 57, 326},
		{"ReaderReady", 42, 82, 41, 318},
		{"Distinct", 38, 77, 40, 168},
		{"FreshLoop", 8, 12, 5, 6},
		{"FieldWait", 33, 66, 34, 156},
		{"FieldNoise", 38, 77, 40, 168},
		{"Drain", 19, 28, 10, 26},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, mutexDir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"LostLock", "MixedGap", "LoopCondAlias", "DoubleUnlock", "UnlockedWait", "ConditionalWait", "RebindCond", "CondAlias", "DifferentLock", "WaitWriterWithReadLock", "WaitReaderWithWriteLock", "ReplaceSignal", "ChangeLocker", "UnboundField", "ReboundField", "AssignFieldInActor", "FieldWrongMutex"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "condition.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedConditionModelSSA(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"TestSignalAndBroadcast", 7, 10, 4, 4},
		{"TestWaiterSets", 28, 52, 25, 50},
		{"TestSignalInSetup", 2, 2, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, pkg.Func(tc.name).AnonFuncs[0], tc.states, tc.steps, tc.runs, tc.all)
		})
	}
}

// These scenarios can lose a notification. When the waiter gets there
// first, the last two panic instead. Check both orders, including a
// channel rendezvous initiated by either side after Broadcast.
func TestFixedConditionReplaySSA(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name, blocked string
		awake         []string
	}{
		{"TestConditionWaitGraph", "0,0,0", nil},
		{"TestWakeHistory", "1,1,0,0", []string{"0,0,1,1,0"}},
		{"TestChannelAfterCondHistory", "1,1,1,0,0", []string{"0,0,1,1,0,1,1,0", "0,0,1,1,1,0,0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixedWithModel(t, pkg.Func(tc.name).AnonFuncs[0])
			code = fmt.Appendf(code, "\nconst blockedSSA = %q\nvar awakeSSA = %#v\n", tc.blocked, tc.awake)
			compareFixedStudy(t, dir, "condreplay", code, pkg.Func(tc.name).AnonFuncs[0])
		})
	}
}

func TestStudySharedConditions(t *testing.T) {
	pkg := loadTestPackage(t, mutexDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"SelectWait", 56, 82, 27, 128},
		{"MethodWait", 30, 42, 13, 14},
		{"CondGap", 25, 35, 11, 12},
		{"SignalGap", 29, 41, 13, 14},
		{"Signals", 132, 230, 99, 0},
		{"Broadcast", 104, 187, 84, 0},
		{"FieldWait", 210, 438, 229, 0},
		{"Distinct", 107, 225, 119, 0},
		{"Drain", 106, 130, 25, 0},
		{"LockerWait", 63, 103, 41, 340},
		{"RWReady", 157, 305, 149, 0},
		{"ReaderReady", 458, 1050, 593, 0},
		{"Recheck", 41, 62, 22, 85},
		{"MixedCondLocks", 63, 103, 41, 460},
		{"FieldLockerWait", 349, 770, 422, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkSharedLoop(t, mutexDir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"ReplaceSignal", "ChangeLocker", "AssignFieldInActor", "RebindCond", "WaitWriterWithReadLock", "WaitReaderWithWriteLock"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileSharedMachine(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "condition.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedLockGroups(t *testing.T) {
	pkg := loadTestPackage(t, mutexDir)
	for _, tc := range []struct {
		name   string
		groups int
	}{
		{"BroadcastGroups", 2}, {"Broadcast", 1}, {"Signals", 0}, {"Slots", 0}, {"Counter", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixedWithModel(t, pkg.Func(tc.name))
			code = fmt.Appendf(code, "\nconst groupsSSA=%d\n", tc.groups)
			checkFixedStudy(t, mutexDir, "lockgroups", code)
		})
	}
}
