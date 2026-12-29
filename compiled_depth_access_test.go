package schedtest

import "testing"

func TestCompiledDepthAccess(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	t.Run("SilentTree", func(t *testing.T) {
		fn := pkg.Func("SilentTree")
		code := frameCode(t, fn, pkg.Func("silentChild"))
		checkFixedFixture(t, dir, "_checks/depth_access.go", code)
		checkCompiledGraph(t, dir, fn, code, 10, 13, 5, 5, 0)
	})
	t.Run("ChannelTree", func(t *testing.T) {
		fn := pkg.Func("ChannelTree")
		code := frameCode(t, fn, pkg.Func("twiceRec"))
		checkCompiledGraph(t, dir, fn, code, 11, 11, 1, 1, 0)
	})
}
