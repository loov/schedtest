package schedtest

import "testing"

func TestCompiledDeferPanic(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("DeferPanic")
	t.Run("inline", func(t *testing.T) {
		compareFixedFixture(t, dir, "deferpanic", fixedWithModel(t, fn), fn)
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedFixture(t, dir, "deferpanic", frameCode(t, fn, pkg.Func("deferredExit")), fn)
	})
}
