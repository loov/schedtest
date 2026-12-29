package schedtest

import "testing"

func TestStudyStackResult(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("StackResult")
	checkFixedGraph(t, dir, fn, 60, 100, 42, 252)
	code := frameCode(t, fn, pkg.Func("resultDepth"))
	checkStudyGraph(t, dir, fn, code, 60, 100, 42, 252, 0)
	checkFixedStudy(t, dir, "stackresult", code)
}
