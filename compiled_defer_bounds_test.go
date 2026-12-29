package schedtest

import "testing"

func TestCompiledDeferredBounds(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("DeferredBounds")
	t.Run("inline", func(t *testing.T) {
		compareFixedFixture(t, dir, "deferbounds", fixedWithModel(t, fn), fn)
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedFixture(t, dir, "deferbounds", frameCode(t, fn, pkg.Func("deferredBounds")), fn)
	})
}
