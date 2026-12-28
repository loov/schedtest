package schedtest

import (
	"strings"
	"testing"
)

func TestFixedTryLockSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/trylock"
	pkg := studyPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestShared$", ".") })
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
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
	for _, name := range []string{"Unchecked", "FailureBranch", "DeferredFailure", "WrongMode", "WrongReceiver", "AfterJoin", "Duplicate", "Loop", "Stale", "Consumed", "Transfer", "Condition", "Symmetric"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedTryLockReplaySSA(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := studyPackage(t, dir)
	// In "load then Unlock", TryLock can fail after the holder
	// reads stopped but before the holder releases the lock.
	fn := pkg.Func("TestLitmus").AnonFuncs[13]
	compareFixedStudy(t, dir, "tryreplay", fixedWithModel(t, fn))
}

func TestStudySharedTryLock(t *testing.T) {
	const dir = "internal/ssac/testdata/trylock"
	pkg := studyPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Plain", 30, 42, 14, 24},
		{"Observe", 36, 57, 23, 58},
		{"MustHold", 5, 5, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkSharedLoop(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"Unchecked", "Stale", "Windows", "FailedWrite", "Read"} {
		t.Run(name, func(t *testing.T) {
			if _, err := sharedBoundaryMachine(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
