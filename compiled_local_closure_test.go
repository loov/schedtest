package schedtest

import (
	"strings"
	"testing"
)

func TestFixedLocalClosures(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("LocalClosures")
	checkFixedGraph(t, dir, fn, 51, 104, 55, 280)
	code := frameCode(t, fn, pkg.Func("pausedElement"))
	checkCompiledGraph(t, dir, fn, code, 51, 104, 55, 280, 0)
	checkFixedGraph(t, dir, pkg.Func("RepeatedLocalClosures"), 6, 7, 2, 2)
	for _, name := range []string{"ReplaceLocalView", "RedirectLocalPointer", "LateLocalPointer"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "local_closure_test.go:") {
			t.Fatalf("%s: expected source diagnostic for reassigned capture, got %v", name, err)
		}
	}
	runGoTests(t, dir, "TestLocalClosuresShared")
	setTestOverlay(t, map[string]string{})
	out := runGoTests(t, dir, "TestLocalClosures")
	if !strings.Contains(out, "schedtest: compiled scenarios") {
		t.Fatal(out)
	}
}
