package schedtest

import (
	"strings"
	"testing"
)

func TestFixedSetupGlobalSSA(t *testing.T) {
	// The receive must complete before reading the other operand.
	t.Run("OperandOrder", func(t *testing.T) {
		const dir = "internal/modeltest"
		pkg := studyPackage(t, dir)
		checkFixedGraph(t, dir, pkg.Func("TestOperandOrderActors").AnonFuncs[1], 7, 10, 4, 5)
		fn := pkg.Func("TestOperandOrderCondition").AnonFuncs[0]
		if _, err := emitFixed(fn, studyAnalysis(fn)); err == nil || !strings.Contains(err.Error(), "operand_order_test.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	const dir = "internal/ssac/testdata/setupglobal"
	pkg := studyPackage(t, dir)
	t.Run("Joined", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Joined"), 3, 3, 2, 2) })
	t.Run("EarlyCopy", func(t *testing.T) {
		if _, err := studyFixed(pkg.Func("EarlyCopy")); err == nil || !strings.Contains(err.Error(), "order.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Reset", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Reset"), 3, 3, 2, 2) })
	t.Run("Relay", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Relay"), 11, 20, 10, 10) })
	t.Run("Lanes", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Lanes"), 3, 4, 2, 2) })
	t.Run("RunTest", func(t *testing.T) { studyRun(t, dir, "go", "test", "-count=1", ".") })
	for _, name := range []string{"ActorOnly", "HelperOnly", "Before", "Conditional", "Composite"} {
		t.Run(name, func(t *testing.T) {
			if _, err := studyFixed(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}
