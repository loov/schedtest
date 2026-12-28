package schedtest

import "testing"

func TestStudyActorRecovery(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	fn := pkg.Func("RecoveredResult")
	t.Run("inline", func(t *testing.T) {
		compareFixedStudy(t, dir, "actorrecover", fixedWithModel(t, fn))
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedStudy(t, dir, "actorrecover", frameCode(t, fn, pkg.Func("recoverResult")))
	})
}
