package schedtest

import (
	"strings"
	"testing"
)

func TestFixedUnusedReceiverSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/setupglobal"
	pkg := loadTestPackage(t, dir)
	t.Run("Push", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Push"), 3, 3, 1, 1) })
	t.Run("RunTest", func(t *testing.T) { runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^TestCasePush$", ".") })
	for _, name := range []string{"ReadsReceiver", "CapturesReceiver", "ReusesReceiver", "StoredReceiver", "ReadsInHelper"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "receiver.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	const model = "internal/modeltest"
	printed := loadTestPackage(t, model).Func("TestGlobalPrinted")
	for _, fn := range printed.AnonFuncs[:6] {
		t.Run(fn.Name(), func(t *testing.T) {
			compareFixedStudy(t, model, "receiverpush", fixedWithModel(t, fn), fn)
		})
	}
}
