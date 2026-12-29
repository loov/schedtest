package schedtest

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"
)

//go:embed internal/modeltest/_checks/cond_replay.go
var probeCondReplay []byte

//go:embed internal/compilertest/mutex/_checks/lock_groups.go
var probeLockGroups []byte

//go:embed internal/modeltest/_checks/lock_loop.go
var probeLockLoop []byte

//go:embed internal/modeltest/_checks/try_replay.go
var probeTryReplay []byte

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
			compareFixedFixture(t, modelDir, probeCondReplay, code, fixtureSetup(t, pkg(t).Func(tc.name), ""))
		})
	}
}

func TestCompiledSharedConditions(t *testing.T) {
	pkg := fixturePackage(mutexDir)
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
			checkFixedFixture(t, mutexDir, probeLockGroups, code)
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
		compareFixedFixture(t, modelDir, probeLockLoop, fixedWithModel(t, fn), fn)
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

func TestFixedTryLockReplay(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	// In "load then Unlock", TryLock can fail after the holder
	// reads stopped but before the holder releases the lock.
	fn := fixtureSetup(t, pkg.Func("TestLitmus"), "load then Unlock")
	compareFixedFixture(t, modelDir, probeTryReplay, fixedWithModel(t, fn), fn)
}

func TestCompiledSharedTryLock(t *testing.T) {
	pkg := fixturePackage(trylockDir)
	for _, name := range []string{"Unchecked", "Stale", "DeferredFailure", "WrongMode", "ReaderCondition"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileSharedMachine(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
