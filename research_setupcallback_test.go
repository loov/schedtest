package schedtest

import (
	"strings"
	"testing"
)

func TestFixedSetupCallbackSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/setupcallback"
	pkg := studyPackage(t, dir)
	t.Run("Distinct", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Distinct"), 8, 27, 20, 72) })
	t.Run("Loop", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Loop"), 8, 24, 17, 54) })
	t.Run("Pause", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Pause"), 4, 5, 2, 2) })
	t.Run("RunTest", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", "-run", "^TestCaseCallbacks$", ".") })
	for _, name := range []string{"Mutable", "ActorStore", "Escaped", "Captured", "Dynamic", "Nil", "Foreign"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
