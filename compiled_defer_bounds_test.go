package schedtest

import "testing"

func TestStudyDeferredBounds(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("DeferredBounds")
	t.Run("inline", func(t *testing.T) {
		compareFixedStudy(t, dir, "deferbounds", fixedWithModel(t, fn))
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedStudy(t, dir, "deferbounds", frameCode(t, fn, pkg.Func("deferredBounds")))
	})
}
