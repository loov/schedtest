package schedtest

import (
	"strings"
	"testing"
)

func TestFixedElementArgSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	t.Run("Slice", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("ElementArg"), 12, 13, 4, 4) })
	t.Run("Array", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("ArrayArg"), 3, 3, 2, 2) })
	t.Run("Escape", func(t *testing.T) {
		if _, err := studyFixed(pkg.Func("EscapeElementArg")); err == nil || !strings.Contains(err.Error(), "element.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Protected", func(t *testing.T) {
		const model = "internal/modeltest"
		fn := studyPackage(t, model).Func("TestProtectedMemory").AnonFuncs[0]
		checkFixedGraph(t, model, fn, 8, 12, 5, 6)
	})
}

func TestFixedRebindElementSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	checkFixedGraph(t, dir, studyPackage(t, dir).Func("RebindElement"), 8, 8, 3, 3)
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^Test(CaseArguments|StructShared)$", ".")
}
