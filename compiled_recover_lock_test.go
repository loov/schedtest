package schedtest

import "testing"

func TestCompiledRecoverAfterPark(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	fn := fixtureSetup(t, pkg.Func("TestRecoverAfterPark"), "")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraph(t, dir, fn, 11, 16, 6, 7)
	})
	t.Run("frame", func(t *testing.T) {
		code := frameCode(t, fn, pkg.Func("lockAfterPanic"))
		checkCompiledGraph(t, dir, fn, code, 11, 16, 6, 7, 0)
	})
}

func TestCompiledDeferredAcquire(t *testing.T) {
	const dir = "internal/ssac/testdata/mutex"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("DeferredAcquire")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraph(t, dir, fn, 4, 5, 2, 2)
	})
	t.Run("frame", func(t *testing.T) {
		code := frameCode(t, fn, pkg.Func("acquireAfterRecover"))
		checkCompiledGraph(t, dir, fn, code, 4, 5, 2, 2, 0)
	})
}
