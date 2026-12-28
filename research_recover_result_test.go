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

func TestStudyRecoveryWrites(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	fn := pkg.Func("RecoveryWrites")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraph(t, dir, fn, 14, 17, 4, 4)
	})
	for _, target := range []string{"reportFault", "assignFault"} {
		t.Run(target, func(t *testing.T) {
			checkStudyGraph(t, dir, fn, frameCode(t, fn, pkg.Func(target)), 14, 17, 4, 4, 0)
		})
	}
}
