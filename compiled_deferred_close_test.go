package schedtest

import (
	"strings"
	"testing"
)

func TestFixedDeferredClose(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"DeferredEarly", "DeferredOther", "DeferredLater", "DeferredTwice", "DeferredMix", "DeferredLoop", "DeferredNil", "DeferredRebind", "DeferredPointer", "DeferredClosure"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "deferred.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("DeferredProbe", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("DeferredProbe"), 17, 26, 10, 16) })
	t.Run("DeferredOrder", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("DeferredOrder"), 2, 2, 1, 1) })
	t.Run("DeferredOnly", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("DeferredOnly"), 4, 5, 2, 2) })
	t.Run("DeferredHelper", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("DeferredHelper"), 12, 18, 7, 11) })
	t.Run("DeferredPanic", func(t *testing.T) {
		compareFixedFixture(t, dir, "_checks/close_panic.go", fixedWithModel(t, pkg.Func("DeferredPanic")), pkg.Func("DeferredPanic"))
	})
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, dir, "TestCaseDeferredClose", "TestDeferredCloseShared")
	})
	const model = "internal/modeltest"
	m := loadTestPackage(t, model)
	t.Run("TestDeferredClose", func(t *testing.T) {
		checkFixedGraph(t, model, fixtureSetup(t, m.Func("TestDeferredClose"), ""), 9, 12, 4, 6)
	})
	t.Run("fusedDeferredClose", func(t *testing.T) { checkFixedGraph(t, model, m.Func("fusedDeferredClose"), 16, 24, 9, 16) })
}

func TestFixedAtomicClose(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	t.Run("ReverseClose", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("ReverseClose"), 2, 2, 1, 1) })
	t.Run("OptionalStore", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg.Func("OptionalStore")); err == nil || !strings.Contains(err.Error(), "atomicclose.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("AtomicClose", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("AtomicClose"), 18, 26, 9, 16) })
}

func TestCompiledSharedClose(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	t.Run("DeferredOrder", func(t *testing.T) { checkSharedLoop(t, dir, pkg.Func("DeferredOrder"), 4, 4, 1, 1) })
	t.Run("DeferredOnly", func(t *testing.T) { checkSharedLoop(t, dir, pkg.Func("DeferredOnly"), 12, 18, 7, 10) })
	t.Run("DeferredHelper", func(t *testing.T) { checkSharedLoop(t, dir, pkg.Func("DeferredHelper"), 21, 33, 13, 53) })
	t.Run("AtomicClose", func(t *testing.T) { checkSharedLoop(t, dir, pkg.Func("AtomicClose"), 28, 43, 16, 47) })
}
