package schedtest

import (
	"strings"
	"testing"
)

func TestFixedTryLock(t *testing.T) {
	const dir = "internal/ssac/testdata/trylock"
	pkg := loadTestPackage(t, dir)
	// A successful attempt can signal before the other actor locks.
	// Only the interpreter retains Cond's copy checker after a signal
	// with no waiters. The condition cannot be copied here.
	t.Run("WaitReady", func(t *testing.T) {
		checkFixedGraphMerges(t, dir, pkg.Func("WaitReady"), 85, 157, 73, 504, 2)
	})
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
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
			checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"Unchecked", "FailureBranch", "DeferredFailure", "WrongMode", "WrongReceiver", "AfterJoin", "Duplicate", "Loop", "Stale", "Consumed", "Transfer", "ReaderCondition", "Symmetric"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedTryLockReplay(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	// In "load then Unlock", TryLock can fail after the holder
	// reads stopped but before the holder releases the lock.
	fn := fixtureSetup(t, pkg.Func("TestLitmus"), "load then Unlock")
	compareFixedFixture(t, dir, "_checks/try_replay.go", fixedWithModel(t, fn), fn)
}

func TestCompiledSharedTryLock(t *testing.T) {
	const dir = "internal/ssac/testdata/trylock"
	pkg := loadTestPackage(t, dir)
	t.Run("WaitReady", func(t *testing.T) {
		checkSharedGraphMerges(t, dir, pkg.Func("WaitReady"), 146, 266, 121, 1441, 4)
	})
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
			checkSharedLoop(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"Unchecked", "Stale", "DeferredFailure", "WrongMode", "ReaderCondition"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileSharedMachine(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestCompiledTryLockHistory(t *testing.T) {
	const dir = "internal/ssac/testdata/trylock"
	pkg := loadTestPackage(t, dir)
	code, err := compileSharedMachine(pkg.Func("TryShared"))
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, "_checks/try_history.go", code)
}
