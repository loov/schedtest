package schedtest

import (
	"strings"
	"testing"
)

func TestFixedStructSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	t.Run("SharedMemory", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestStructShared$", ".") })
	pkg := studyPackage(t, dir)
	t.Run("Fields", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Fields"), 14, 20, 7, 8) })
	t.Run("Loop", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Loop"), 3, 3, 1, 1) })
	for _, name := range []string{"Copy", "WrongLock", "Mutable", "Contract", "Ordered"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
