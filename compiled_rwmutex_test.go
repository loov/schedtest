package schedtest

import (
	"strings"
	"testing"
)

func TestFixedRWMutex(t *testing.T) {
	const dir = "internal/ssac/testdata/rwmutex"
	pkg := loadTestPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
	t.Run("TryRead", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("TryRead"), 3, 3, 1, 1) })
	t.Run("TryWrite", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("TryWrite"), 5, 5, 1, 1) })
	t.Run("Setup", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Setup"), 1, 1, 1, 1) })
	t.Run("Readers", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Readers"), 68, 136, 69, 576) })
	t.Run("Mixed", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Mixed"), 20, 30, 11, 21) })
	t.Run("Nested", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Nested"), 19, 29, 11, 21) })
	t.Run("Recursive", func(t *testing.T) {
		compareFixedFixture(t, dir, "_checks/rw_replay.go", fixedWithModel(t, pkg.Func("Recursive")), pkg.Func("Recursive"))
	})
	for _, name := range []string{"WrongRead", "WrongWrite", "Twice", "Foreign", "Conditional", "Different", "Loop", "Symmetric", "DeferredTry", "DeferredRead", "DeferredWrite"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedRWMutexModel(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	t.Run("fusedWriter", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("fusedWriter"), 17, 25, 9, 16) })
	t.Run("queuedWriters", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("queuedWriters"), 60, 109, 51, 224) })
	t.Run("TestUncontendedWriteLock", func(t *testing.T) {
		checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func("TestUncontendedWriteLock"), ""), 2, 2, 1, 1)
	})
	t.Run("TestDependencies", func(t *testing.T) {
		checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func("TestDependencies"), "writer"), 8, 12, 5, 6)
	})
}

func TestCompiledSharedRWMutex(t *testing.T) {
	const dir = "internal/ssac/testdata/rwmutex"
	pkg := loadTestPackage(t, dir)
	checkSharedLoop(t, dir, pkg.Func("Mixed"), 52, 81, 30, 380)
	checkSharedLoop(t, dir, pkg.Func("SharedField"), 157, 331, 175, 16100)
	src, err := compileSharedMachine(pkg.Func("SharedField"))
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, "_checks/rw_shared.go", src)
}

func TestCompiledLockers(t *testing.T) {
	const dir = "internal/ssac/testdata/rwmutex"
	pkg := loadTestPackage(t, dir)
	t.Run("reader", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("LockerCalls"), 13, 19, 7, 10)
		checkSharedLoop(t, dir, pkg.Func("LockerCalls"), 33, 50, 18, 78)
	})
	t.Run("overlap", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("SharedReaders"), 68, 136, 69, 576) })
	t.Run("mutex", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("BoxedMutex"), 14, 20, 7, 8) })
	t.Run("captured", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("CapturedLockers"), 13, 19, 7, 10)
		checkSharedLoop(t, dir, pkg.Func("CapturedLockers"), 51, 82, 32, 406)
	})
	t.Run("distinct", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("DistinctLockers"), 15, 24, 10, 20)
		checkSharedLoop(t, dir, pkg.Func("DistinctLockers"), 35, 60, 26, 252)
	})
	for _, name := range []string{"WrongLocker", "EscapeLocker", "MutableLocker", "ReboundLocker"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
