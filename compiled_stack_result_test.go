package schedtest

import "testing"

func TestCompiledStackResult(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("StackResult")
	checkFixedGraph(t, dir, fn, 60, 100, 42, 252)
	code := frameCode(t, fn, pkg.Func("resultDepth"))
	checkCompiledGraph(t, dir, fn, code, 60, 100, 42, 252, 0)
	checkFixedFixture(t, dir, "_checks/stack_result.go", code)
}
