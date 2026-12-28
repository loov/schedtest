package schedtest

import "testing"

func TestStudyCallbackPanic(t *testing.T) {
	const dir = "internal/ssac/testdata/structcase"
	pkg := studyPackage(t, dir)
	fn := pkg.Func("CallbackPanic")
	t.Run("inline", func(t *testing.T) {
		checkFaultArms(t, dir, fn, 1, "s.W0")
	})
	t.Run("frame", func(t *testing.T) {
		code := frameCode(t, fn, pkg.Func("invokeThen"))
		checkFaultCode(t, dir, fn, code, 1, "s.W0")
	})
}
