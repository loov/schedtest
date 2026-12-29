package schedtest

import "testing"

func TestStudyDeferredDivide(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("DeferredDivide")
	t.Run("inline", func(t *testing.T) {
		compareFixedStudy(t, dir, "deferdivide", fixedWithModel(t, fn))
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedStudy(t, dir, "deferdivide", frameCode(t, fn, pkg.Func("divideResult")))
	})
}
