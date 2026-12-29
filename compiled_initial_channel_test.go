package schedtest

import (
	"fmt"
	"strings"
	"testing"
)

func TestFixedInitialChannelSSA(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	t.Run("Initial", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("Initial"), 5, 5, 1, 1)
	})
	for _, name := range []string{"FullSetup", "BlockedSetup", "ClosedSetup", "ClosedTwiceSetup", "SendAfterSetup", "CloseAfterSetup"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "initial.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("Boundary", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", "-run", "^(TestInitialShared|TestCaseInitial)$", ".")
		runTestCommand(t, "internal/ssac/testdata/caseinput", "go", "test", "-count=1", "-run", "^TestPrefillSize$", ".")
	})
	const model = "internal/modeltest"
	m := loadTestPackage(t, model)
	t.Run("TestSelectCannotPark", func(t *testing.T) {
		checkFixedGraph(t, model, m.Func("TestSelectCannotPark").AnonFuncs[0], 8, 12, 5, 6)
	})
	for _, name := range []string{"TestSelectVariants", "TestNativeImplicitChoice"} {
		t.Run(name, func(t *testing.T) {
			fn := m.Func(name).AnonFuncs[0]
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst firstFailsSSA=%t\n", name == "TestNativeImplicitChoice")
			compareFixedStudy(t, model, "initialpanic", code, fn)
		})
	}
}
