package schedtest

import "testing"

func TestStudyPublishDepth(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("PublishDepth")
	checkFixedGraph(t, dir, fn, 8, 10, 4, 4)
	code := frameCode(t, fn, pkg.Func("pickDepth"))
	checkStudyGraph(t, dir, fn, code, 8, 10, 4, 4, 0)
	checkFixedStudy(t, dir, "stackpublish", code)
}
