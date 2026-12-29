package schedtest

import "testing"

func TestCompiledCallbackPanic(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("CallbackPanic")
	t.Run("inline", func(t *testing.T) {
		checkFaultArms(t, dir, fn, 1, "s.W0")
	})
	t.Run("frame", func(t *testing.T) {
		code := frameCode(t, fn, pkg.Func("invokeThen"))
		checkFaultCode(t, dir, fn, code, 1, "s.W0")
	})
}

// TestRecover calls the same helper twice. The first callback panics
// while holding a mutex, and the second returns without taking a lock.
// A later lock by the actor requires the first callback's unlock.
func TestCompiledRecoverCallback(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	fn := fixtureSetup(t, pkg.Func("TestRecover"), "")
	t.Run("inline", func(t *testing.T) {
		checkFixedGraph(t, dir, fn, 4, 4, 1, 1)
	})
	t.Run("frame", func(t *testing.T) {
		code := frameCode(t, fn, pkg.Func("safely"))
		checkCompiledGraph(t, dir, fn, code, 4, 4, 1, 1, 0)
	})
}
