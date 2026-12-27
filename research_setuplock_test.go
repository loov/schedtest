package schedtest

import (
	"strings"
	"testing"
)

func TestFixedSetupLockSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/setuplock"
	pkg := studyPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestShared$", ".") })
	t.Run("Publish", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Publish"), 12, 20, 9, 16) })
	t.Run("Branch", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Branch"), 11, 18, 8, 16) })
	t.Run("Fresh", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Fresh"), 24, 50, 27, 80) })
	t.Run("Overlap", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Overlap"), 27, 50, 24, 55) })
	t.Run("Store", func(t *testing.T) {
		fn := pkg.Func("Store")
		checkFixedGraph(t, dir, fn, 7, 9, 3, 3)
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			t.Fatal(err)
		}
		// Model a package with a lock order. A foreign release can
		// now park after Store even without a try-lock.
		a.holders = true
		if _, err := emitFixed(fn, &a); err == nil || !strings.Contains(err.Error(), "program.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	for _, name := range []string{
		"Conflict", "Group", "Repeated", "Duplicate", "Joined",
		"WrongRead", "WrongWrite", "Different", "Blocked", "TwoReaders", "SetupTry", "Loop", "Lanes",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedSetupLockModelSSA(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := studyPackage(t, dir)
	t.Run("tryBehindWriter", func(t *testing.T) {
		// This package declares a lock order, so the model tracks
		// holders. Releasing an anonymous setup read lock while a
		// second reader holds it offers a choice of which to drop.
		fn := pkg.Func("tryBehindWriter")
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			t.Fatal(err)
		}
		if !a.holders {
			t.Fatal("expected holder tracking")
		}
		if _, err := emitFixed(fn, &a); err == nil || !strings.Contains(err.Error(), "semantics_test.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("TestWriterMutexWindows", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("TestWriterMutexWindows").AnonFuncs[2], 17, 24, 8, 12)
	})
	t.Run("TestAnnouncedWriter", func(t *testing.T) {
		// The setup reader and the extra TryRLock are released by
		// the same actor, so there is no choice of another holder.
		checkFixedGraph(t, dir, pkg.Func("TestAnnouncedWriter").AnonFuncs[0], 21, 29, 9, 15)
	})
}
