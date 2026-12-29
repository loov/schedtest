package schedtest

import (
	"strings"
	"testing"
)

func TestFixedViewCallbacksSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("ViewCallbacks")
	checkFixedGraph(t, dir, fn, 60, 122, 64, 280)
	code := frameCode(t, fn, pkg.Func("pausedElement"))
	checkStudyGraph(t, dir, fn, code, 60, 122, 64, 280, 0)
	for _, name := range []string{"ReplaceView", "RedirectPointer"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "view_closure_test.go:") {
			t.Fatalf("%s: expected source diagnostic for reassigned capture, got %v", name, err)
		}
	}
}
