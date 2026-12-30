package schedtest

import (
	_ "embed"
	"strings"
	"testing"
)

//go:embed internal/modeltest/_checks/receiver_push.go
var probeReceiverPush []byte

func TestFixedModelCalls(t *testing.T) {
	pkg := fixturePackage(modelDir)
	t.Run("ClosureRelocation", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestClosureRelocation"), ""), 3, 3, 1, 1)
	})
	t.Run("IntegralConstants", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestIntegralConstants"), ""), 1, 1, 1, 1)
	})
	for _, tc := range []struct {
		name string
		row  string
	}{
		{"TestContractSharedMemory", ""},
		{"TestLockStateReductions", "locked"},
		{"TestSnapshotHistory", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg(t).Func(tc.name), tc.row)
			if _, err := compileFixedSetup(fn); err == nil || !strings.Contains(err.Error(), "unsupported modeled helper") {
				t.Fatalf("missing modeled call diagnostic: %v", err)
			}
		})
	}
}

func TestFixedResultDefer(t *testing.T) {
	pkg := fixturePackage(dynamicDir)
	for _, name := range []string{"externalDefer", "conditionalDefer", "dynamicChannel"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "frames_test.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedCallback(t *testing.T) {
	t.Run("Unused", func(t *testing.T) {
		fn := loadTestPackage(t, modelDir).Func("unusedLogCallback")
		checkFixedGraph(t, modelDir, fn, 1, 1, 1, 1)
	})
}

func TestFixedHelperFlow(t *testing.T) {
	const dir = "internal/compilertest/helperflow"
	pkg := fixturePackage(dir)
	for _, name := range []string{"Taken", "Dynamic", "Endless", "OverBudget"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedUnusedReceiver(t *testing.T) {
	const dir = "internal/compilertest/setupglobal"
	pkg := fixturePackage(dir)
	for _, name := range []string{"ReadsReceiver", "CapturesReceiver", "ReusesReceiver", "StoredReceiver", "ReadsInHelper"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "receiver.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	modelPkg := fixturePackage(modelDir)
	for _, row := range []string{"printedCount", "loggedCount", "helpedCount", "readCount", "comparedCount", "assertedCount"} {
		t.Run("TestGlobalPrinted/"+row, func(t *testing.T) {
			fn := fixtureSetup(t, modelPkg(t).Func("TestGlobalPrinted"), row)
			compareFixedFixture(t, modelDir, probeReceiverPush, fixedWithModel(t, fn), fn)
		})
	}
}
