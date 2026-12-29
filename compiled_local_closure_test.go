package schedtest

import (
	"strings"
	"testing"
)

func TestFixedLocalClosuresSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("LocalClosures")
	checkFixedGraph(t, dir, fn, 51, 104, 55, 280)
	code := frameCode(t, fn, pkg.Func("pausedElement"))
	checkStudyGraph(t, dir, fn, code, 51, 104, 55, 280, 0)
	checkFixedGraph(t, dir, pkg.Func("RepeatedLocalClosures"), 6, 7, 2, 2)
	for _, name := range []string{"ReplaceLocalView", "RedirectLocalPointer", "LateLocalPointer"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "local_closure_test.go:") {
			t.Fatalf("%s: expected source diagnostic for reassigned capture, got %v", name, err)
		}
	}
	runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestLocalClosuresShared$", ".")
	setTestOverlay(t, map[string]string{})
	out := runTestCommand(t, dir, "go", "test", "-count=1", "-v", "-run", "^TestLocalClosures$", ".")
	if !strings.Contains(out, "schedtest: compiled SSA runner") {
		t.Fatal(out)
	}
}
