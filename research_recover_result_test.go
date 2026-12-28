package schedtest

import "testing"

func TestStudyRecoverResult(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	fn := pkg.Func("RecoverBool")
	t.Run("inline", func(t *testing.T) {
		compareFixedStudy(t, dir, "recoverresult", fixedWithModel(t, fn))
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedStudy(t, dir, "recoverresult", frameCode(t, fn, pkg.Func("reportFault")))
	})
}
