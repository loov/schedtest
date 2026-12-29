package schedtest

import (
	"strings"
	"testing"
)

func TestFixedUnusedReceiver(t *testing.T) {
	const dir = "internal/ssac/testdata/setupglobal"
	pkg := loadTestPackage(t, dir)
	t.Run("Push", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Push"), 3, 3, 1, 1) })
	t.Run("Run", func(t *testing.T) { runGoTests(t, dir, "TestCasePush") })
	for _, name := range []string{"ReadsReceiver", "CapturesReceiver", "ReusesReceiver", "StoredReceiver", "ReadsInHelper"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "receiver.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	const model = "internal/modeltest"
	modelPkg := fixturePackage(model)
	for _, row := range []string{"printedCount", "loggedCount", "helpedCount", "readCount", "comparedCount", "assertedCount"} {
		t.Run("TestGlobalPrinted/"+row, func(t *testing.T) {
			fn := fixtureSetup(t, modelPkg(t).Func("TestGlobalPrinted"), row)
			compareFixedFixture(t, model, "_checks/receiver_push.go", fixedWithModel(t, fn), fn)
		})
	}
}
