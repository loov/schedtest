package schedtest

import (
	"strings"
	"testing"
)

func TestFixedStructSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	t.Run("SharedMemory", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestStructShared$", ".")
	})
	pkg := loadTestPackage(t, dir)
	t.Run("Fields", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Fields"), 14, 20, 7, 8) })
	t.Run("Loop", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Loop"), 3, 3, 1, 1) })
	t.Run("Counter", func(t *testing.T) {
		const dir = "examples/basic"
		checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("TestCounter").AnonFuncs[0], 8, 12, 5, 6)
	})
	t.Run("Pause", func(t *testing.T) {
		const dir = "internal/ssac/testdata/fixed"
		checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("Pause"), 2, 2, 1, 1)
	})
	t.Run("Nested", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Nested"), 38, 52, 15, 16) })
	t.Run("Results", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Results"), 11, 11, 2, 2) })
	t.Run("Repeat", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Repeat"), 3, 3, 1, 1) })
	t.Run("Initialized", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Initialized"), 1, 1, 1, 1) })
	t.Run("AliasMethod", func(t *testing.T) {
		const dir = "internal/modeltest"
		checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("TestAliasMethod").AnonFuncs[0], 1, 1, 1, 1)
	})
	t.Run("Escape", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Escape"), 2, 2, 1, 1) })
	for _, name := range []string{"Copy", "ArrayCopy", "WrongLock", "Mutable", "Contract", "Ordered", "Recursive", "Other", "Closure", "Budget"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
