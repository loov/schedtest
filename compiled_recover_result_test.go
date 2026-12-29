package schedtest

import "testing"

func TestCompiledRecoverResult(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("RecoverBool")
	t.Run("inline", func(t *testing.T) {
		compareFixedFixture(t, dir, "recoverresult", fixedWithModel(t, fn), fn)
	})
	t.Run("frame", func(t *testing.T) {
		compareFixedFixture(t, dir, "recoverresult", frameCode(t, fn, pkg.Func("reportFault")), fn)
	})
}

func TestCompiledRecoveryWrites(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("RecoveryWrites")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraph(t, dir, fn, 14, 17, 4, 4)
	})
	for _, target := range []string{"reportFault", "assignFault"} {
		t.Run(target, func(t *testing.T) {
			checkCompiledGraph(t, dir, fn, frameCode(t, fn, pkg.Func(target)), 14, 17, 4, 4, 0)
		})
	}
}

// All four inner exits reach the outer choice. The model retains five
// more states after the inner call. Check every suffix of each merge.
func TestCompiledRecoverNested(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("NestedRecovery")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraphMerges(t, dir, fn, 11, 15, 5, 8, 5)
	})
	t.Run("frame", func(t *testing.T) {
		checkCompiledGraph(t, dir, fn, frameCode(t, fn, pkg.Func("outerFault")), 11, 15, 5, 8, 5)
	})
}
