package schedtest

import "testing"

func TestStudyRecoverResult(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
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
	pkg := loadTestPackage(t, dir)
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

// All four inner exits reach the outer choice. The model retains five
// more states after the inner call. Check every suffix of each merge.
func TestStudyRecoverNested(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("NestedRecovery")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraphMerges(t, dir, fn, 11, 15, 5, 8, 5)
	})
	t.Run("frame", func(t *testing.T) {
		checkStudyGraph(t, dir, fn, frameCode(t, fn, pkg.Func("outerFault")), 11, 15, 5, 8, 5)
	})
}
