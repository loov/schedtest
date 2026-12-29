package schedtest

import (
	"strings"
	"testing"
)

func TestFixedLockLoop(t *testing.T) {
	const dir = "internal/ssac/testdata/loops"
	fn := loadTestPackage(t, dir).Func("paired")
	t.Run("helper", func(t *testing.T) { checkFixedGraph(t, dir, fn, 15, 24, 10, 20) })
	t.Run("branches", func(t *testing.T) { checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("loopBranch"), 5, 7, 3, 4) })
	t.Run("shared", func(t *testing.T) {
		checkSharedLoop(t, dir, fn, 47, 64, 18, 36)
	})
	t.Run("local", func(t *testing.T) {
		const model = "internal/modeltest"
		fn := fixtureSetup(t, loadTestPackage(t, model).Func("TestLoopLocal"), "")
		compareFixedFixture(t, model, "_checks/lock_loop.go", fixedWithModel(t, fn), fn)
	})
}

func TestFixedLockLoopLimits(t *testing.T) {
	pkg := loadTestPackage(t, "internal/ssac/testdata/loops")
	for _, name := range []string{"loopUnmatched", "loopInitial", "loopWrong", "loopPartial", "loopPartialHelper", "loopDeferred", "loopRead"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), ".go:") {
				t.Fatal(err)
			}
		})
	}
}
