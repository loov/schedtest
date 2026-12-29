package schedtest

import "testing"

func TestCompiledPublishDepth(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("PublishDepth")
	checkFixedGraph(t, dir, fn, 8, 10, 4, 4)
	code := frameCode(t, fn, pkg.Func("pickDepth"))
	checkCompiledGraph(t, dir, fn, code, 8, 10, 4, 4, 0)
	checkFixedFixture(t, dir, "_checks/stack_publish.go", code)
}
