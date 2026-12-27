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
		if _, err := studyFixed(pkg.Func("NilElementResult")); err == nil || !strings.Contains(err.Error(), "element.go:") {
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
}

func TestFixedElementBoundarySSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	// Run the SharedMemory reference before trapping legacy dispatch
	// in both go test builds that exercise RunTest.
	studyRun(t, dir, "go", "test", "-count=1", "-run", "^Test(StructShared|PublishedShared)$", ".")
	guardBoundary(t, map[string]string{})
	out := studyRun(t, dir, "go", "test", "-count=1", "-v", "-run", "^Test(CaseArguments|PublishedElements|ViewCallbacks)$", ".")
	if strings.Count(out, "schedtest: compiled SSA runner") != 3 {
		t.Fatal(out)
	}
}

func TestFixedElementResultsSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"EscapeElementArg", 1, 1, 1, 1},
		{"GuardedIndex", 2, 2, 1, 1},
		{"ReturnElement", 3, 4, 2, 2},
		{"ReturnPair", 12, 13, 4, 4},
		{"ReturnMoved", 23, 36, 14, 20},
		{"ReturnClosure", 2, 2, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
}

func TestFixedIndexFaultsSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	for _, name := range []string{"BadSliceIndex", "BadArrayIndex", "BadUnsignedIndex", "BadReboundIndex", "BadStride"} {
		t.Run(name, func(t *testing.T) {
			compareFixedStudy(t, dir, "framefault", fixedWithModel(t, pkg.Func(name)))
		})
	}
}

func TestFixedDeferredIndexSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	if _, err := studyFixed(pkg.Func("DeferredIndex")); err == nil || !strings.Contains(err.Error(), "element.go:") || !strings.Contains(err.Error(), "deferred cleanup") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
	checkFixedGraph(t, dir, pkg.Func("BoundedIndex"), 4, 4, 2, 2)
}
