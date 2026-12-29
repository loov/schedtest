package schedtest

import "testing"

func TestStudyDepthAccess(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	t.Run("SilentTree", func(t *testing.T) {
		fn := pkg.Func("SilentTree")
		code := frameCode(t, fn, pkg.Func("silentChild"))
		checkFixedStudy(t, dir, "depth_access", code)
		checkStudyGraph(t, dir, fn, code, 10, 13, 5, 5, 0)
	})
	t.Run("ChannelTree", func(t *testing.T) {
		fn := pkg.Func("ChannelTree")
		code := frameCode(t, fn, pkg.Func("twiceRec"))
		checkStudyGraph(t, dir, fn, code, 11, 11, 1, 1, 0)
	})
}
