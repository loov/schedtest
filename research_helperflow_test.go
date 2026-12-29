package schedtest

import (
	"strings"
	"testing"
)

func TestFixedHelperFlowSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/helperflow"
	pkg := loadTestPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) { runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestShared$", ".") })
	t.Run("RunTest", func(t *testing.T) { runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestCaseWidth$", ".") })
	for _, name := range []string{"Loop", "Repeated"} {
		t.Run(name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(name), 8, 12, 5, 6) })
	}
	t.Run("Lanes", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Lanes"), 3, 4, 2, 2) })
	for _, name := range []string{"Taken", "Dynamic", "Endless", "OverBudget"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
