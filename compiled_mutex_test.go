package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedMutex(t *testing.T) {
	pkg := fixturePackage(mutexDir)
	t.Run("Cycle", func(t *testing.T) {
		fn := pkg(t).Func("Cycle")
		code, err := compileFixedSetup(fn)
		if err != nil {
			t.Fatal(err)
		}
		compareFixedFixture(t, mutexDir, "_checks/cycle.go", code, fn)
	})
	for _, name := range []string{"Conditional", "Foreign", "Double", "Lookalike", "TwiceDeferred", "OtherDefer"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedMutexPlan(t *testing.T) {
	pkg := fixturePackage(mutexDir)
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
			code, err := compileFixedSetup(pkg(t).Func(tc.name))
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "LoopCounter" {
				// A loop over identical registrations needs one shared body.
				code = append(code, "\nvar _ [3]frameSSA=worldSSA{}.Actors\n"...)
			}
			code = fmt.Appendf(code, "\nconst resetSSA,statesSSA,stepsSSA=%t,%d,%d\n", tc.reset, tc.states, tc.steps)
			checkFixedFixture(t, mutexDir, "_checks/mutex_plan.go", code)
		})
	}
}

func TestFixedCondition(t *testing.T) {
	pkg := fixturePackage(mutexDir)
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
			checkFixedGraph(t, mutexDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"LostLock", "MixedGap", "LoopCondAlias", "DoubleUnlock", "UnlockedWait", "ConditionalWait", "RebindCond", "CondAlias", "DifferentLock", "WaitWriterWithReadLock", "WaitReaderWithWriteLock", "ReplaceSignal", "ChangeLocker", "UnboundField", "ReboundField", "AssignFieldInActor", "FieldWrongMutex"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "condition.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedConditionModel(t *testing.T) {
	pkg := fixturePackage(modelDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"TestSignalAndBroadcast", 7, 10, 4, 4},
		{"TestWaiterSets", 28, 52, 25, 50},
		{"TestSignalInSetup", 2, 2, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func(tc.name), ""), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
}

// These scenarios can lose a notification. When the waiter gets there
// first, the last two panic instead. Check both orders, including a
// channel rendezvous initiated by either side after Broadcast.
func TestFixedConditionReplay(t *testing.T) {
	pkg := fixturePackage(modelDir)
	for _, tc := range []struct {
		name, blocked string
		awake         []string
	}{
		{"TestConditionWaitGraph", "0,0,0", nil},
		{"TestWakeHistory", "1,1,0,0", []string{"0,0,1,1,0"}},
		{"TestChannelAfterCondHistory", "1,1,1,0,0", []string{"0,0,1,1,0,1,1,0", "0,0,1,1,1,0,0"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixedWithModel(t, fixtureSetup(t, pkg(t).Func(tc.name), ""))
			code = fmt.Appendf(code, "\nconst blockedSSA = %q\nvar awakeSSA = %#v\n", tc.blocked, tc.awake)
			compareFixedFixture(t, modelDir, "_checks/cond_replay.go", code, fixtureSetup(t, pkg(t).Func(tc.name), ""))
		})
	}
}

func TestCompiledSharedConditions(t *testing.T) {
	pkg := fixturePackage(mutexDir)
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
			checkSharedLoop(t, mutexDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"ReplaceSignal", "ChangeLocker", "AssignFieldInActor", "RebindCond", "WaitWriterWithReadLock", "WaitReaderWithWriteLock"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileSharedMachine(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "condition.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedLockGroups(t *testing.T) {
	pkg := fixturePackage(mutexDir)
	for _, tc := range []struct {
		name   string
		groups int
	}{
		{"BroadcastGroups", 2}, {"Broadcast", 1}, {"Signals", 0}, {"Slots", 0}, {"Counter", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code := fixedWithModel(t, pkg(t).Func(tc.name))
			code = fmt.Appendf(code, "\nconst groupsSSA=%d\n", tc.groups)
			checkFixedFixture(t, mutexDir, "_checks/lock_groups.go", code)
		})
	}
}

func TestFixedTryLockAnalysis(t *testing.T) {
	const dir = "internal/compilertest/lockanalysis"
	pkg := fixturePackage(dir)
	for _, tc := range []struct {
		name  string
		steps int
	}{
		{"Plain", 3},
		{"Writer", 5},
		{"Reader", 3},
		{"NoProbe", 2},
		{"Ignored", 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, pkg(t).Func(tc.name), tc.steps, tc.steps, 1, 1)
		})
	}
}

func TestFixedLockLoop(t *testing.T) {
	fn := loadTestPackage(t, loopDir).Func("paired")
	t.Run("helper", func(t *testing.T) { checkFixedGraph(t, loopDir, fn, 15, 24, 10, 20) })
	t.Run("shared", func(t *testing.T) {
		checkSharedLoop(t, loopDir, fn, 47, 64, 18, 36)
	})
	t.Run("local", func(t *testing.T) {
		fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestLoopLocal"), "")
		compareFixedFixture(t, modelDir, "_checks/lock_loop.go", fixedWithModel(t, fn), fn)
	})
}

func TestFixedLockLoopLimits(t *testing.T) {
	pkg := fixturePackage(loopDir)
	for _, name := range []string{"loopUnmatched", "loopInitial", "loopWrong", "loopPartial", "loopPartialHelper", "loopDeferred", "loopRead"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), ".go:") {
				t.Fatal(err)
			}
		})
	}
}

func TestFixedRWMutex(t *testing.T) {
	pkg := fixturePackage(rwmutexDir)
	t.Run("Recursive", func(t *testing.T) {
		compareFixedFixture(t, rwmutexDir, "_checks/rw_replay.go", fixedWithModel(t, pkg(t).Func("Recursive")), pkg(t).Func("Recursive"))
	})
	for _, name := range []string{"WrongRead", "WrongWrite", "Twice", "Foreign", "Conditional", "Different", "Loop", "Symmetric", "DeferredTry", "DeferredRead", "DeferredWrite"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedRWMutexModel(t *testing.T) {
	pkg := fixturePackage(modelDir)
	t.Run("fusedWriter", func(t *testing.T) { checkFixedGraph(t, modelDir, pkg(t).Func("fusedWriter"), 17, 25, 9, 16) })
	t.Run("queuedWriters", func(t *testing.T) { checkFixedGraph(t, modelDir, pkg(t).Func("queuedWriters"), 60, 109, 51, 224) })
	t.Run("TestUncontendedWriteLock", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestUncontendedWriteLock"), ""), 2, 2, 1, 1)
	})
	t.Run("TestDependencies", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestDependencies"), "writer"), 8, 12, 5, 6)
	})
}

func TestCompiledSharedRWMutex(t *testing.T) {
	pkg := loadTestPackage(t, rwmutexDir)

	src, err := compileSharedMachine(pkg.Func("SharedField"))
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, rwmutexDir, "_checks/rw_shared.go", src)
}

func TestCompiledLockers(t *testing.T) {
	pkg := loadTestPackage(t, rwmutexDir)
	for _, name := range []string{"WrongLocker", "EscapeLocker", "MutableLocker", "ReboundLocker"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestFixedTryLock(t *testing.T) {
	pkg := fixturePackage(trylockDir)
	// A successful attempt can signal before the other actor locks.
	// Only the interpreter retains Cond's copy checker after a signal
	// with no waiters. The condition cannot be copied here.
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Condition", 11, 17, 7, 10},
		{"TryShared", 31, 46, 17, 44},
		{"TryWhileRead", 26, 39, 15, 38},
		{"MustHold", 3, 3, 1, 1},
		{"Plain", 16, 22, 8, 11},
		{"Read", 68, 141, 74, 672},
		{"Windows", 51, 80, 30, 167},
		{"FailedWrite", 26, 41, 16, 44},
		{"Join", 36, 57, 23, 66},
		{"Observe", 21, 32, 13, 27},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, trylockDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"Unchecked", "FailureBranch", "DeferredFailure", "WrongMode", "WrongReceiver", "AfterJoin", "Duplicate", "Loop", "Stale", "Consumed", "Transfer", "ReaderCondition", "Symmetric"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedTryLockReplay(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	// In "load then Unlock", TryLock can fail after the holder
	// reads stopped but before the holder releases the lock.
	fn := fixtureSetup(t, pkg.Func("TestLitmus"), "load then Unlock")
	compareFixedFixture(t, modelDir, "_checks/try_replay.go", fixedWithModel(t, fn), fn)
}

func TestCompiledSharedTryLock(t *testing.T) {
	pkg := fixturePackage(trylockDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Read", 68, 141, 74, 672},
		{"Windows", 51, 80, 30, 167},
		{"FailedWrite", 26, 41, 16, 44},
		{"Join", 36, 57, 23, 66},
		{"Plain", 30, 42, 14, 24},
		{"Observe", 36, 57, 23, 58},
		{"Condition", 15, 24, 10, 20},
		{"TryShared", 47, 72, 27, 118},
		{"TryWhileRead", 46, 71, 27, 141},
		{"MustHold", 5, 5, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkSharedLoop(t, trylockDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"Unchecked", "Stale", "DeferredFailure", "WrongMode", "ReaderCondition"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileSharedMachine(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestCompiledTryLockHistory(t *testing.T) {
	pkg := loadTestPackage(t, trylockDir)
	code, err := compileSharedMachine(pkg.Func("TryShared"))
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, trylockDir, "_checks/try_history.go", code)
}
