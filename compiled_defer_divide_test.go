package schedtest

import "testing"

func TestCompiledDeferredDivide(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("DeferredDivide")
	t.Run("inline", func(t *testing.T) {
		compareFixedFixture(t, dir, "deferdivide", fixedWithModel(t, fn), fn)
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedFixture(t, dir, "deferdivide", frameCode(t, fn, pkg.Func("divideResult")), fn)
	})
}
