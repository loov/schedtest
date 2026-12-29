package schedtest

import (
	"strings"
	"testing"
)

func TestFixedSetupCallback(t *testing.T) {
	const dir = "internal/ssac/testdata/setupcallback"
	pkg := loadTestPackage(t, dir)
	t.Run("Distinct", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Distinct"), 8, 27, 20, 72) })
	t.Run("Loop", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Loop"), 8, 24, 17, 54) })
	t.Run("Pause", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Pause"), 4, 5, 2, 2) })
	t.Run("Captured", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Captured"), 2, 5, 4, 4) })
	t.Run("CapturedLoop", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("CapturedLoop"), 8, 21, 14, 36) })
	t.Run("PollTwice", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("PollTwice"), 4, 7, 4, 4) })
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, dir, "TestCaseCallbacks", "TestShared")
	})
	for _, name := range []string{"Mutable", "ActorStore", "Escaped", "UnknownCapture", "Blocking", "Dynamic", "Nil", "Foreign"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedSetupCaptureModel(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	t.Run("FusedClose", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("fusedClose"), 16, 24, 9, 16) })
	for name, row := range map[string]string{"Load": "load then close", "CAS": "failed CAS then close"} {
		t.Run(name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg.Func("TestLitmus"), row)
			compareFixedFixture(t, dir, "_checks/litmus_replay.go", fixedWithModel(t, fn), fn)
		})
	}
}
