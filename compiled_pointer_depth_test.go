package schedtest

import (
	"fmt"
	"testing"
)

func TestCompiledPointerDepth(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("PointerDepth")
	for _, tc := range []struct {
		name   string
		code   []byte
		shared bool
	}{
		{"expanded", fixedWithModel(t, fn), false},
		{"framed", frameCode(t, fn, pkg.Func("rotateDepth")), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedFixture(t, dir, "_checks/pointer_depth.go", fmt.Appendf(tc.code, "\nconst sharedSSA = %t\n", tc.shared))
			checkCompiledGraph(t, dir, fn, tc.code, 112, 116, 15, 15, 0)
		})
	}
}

func TestCompiledPointerResults(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("PointerResults")
	code := frameCode(t, fn, pkg.Func("crossDepth"))
	checkFixedFixture(t, dir, "_checks/pointer_depth_results.go", code)
	checkCompiledGraph(t, dir, fn, code, 32, 38, 10, 10, 0)
	checkFixedGraph(t, dir, fn, 32, 38, 10, 10)
}
