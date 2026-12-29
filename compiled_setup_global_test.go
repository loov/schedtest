package schedtest

import (
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestFixedSetupGlobal(t *testing.T) {
	// The receive must complete before reading the other operand.
	t.Run("OperandOrder", func(t *testing.T) {
		const dir = "internal/modeltest"
		pkg := loadTestPackage(t, dir)
		checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func("TestOperandOrderActors"), "global"), 7, 10, 4, 5)
		fn := fixtureSetup(t, pkg.Func("TestOperandOrderCondition"), "")
		a, err := analyzeFixture(fn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := emitFixed(fn, &a); err == nil || !strings.Contains(err.Error(), "operand_order_test.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	const dir = "internal/ssac/testdata/setupglobal"
	pkg := loadTestPackage(t, dir)
	t.Run("Joined", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Joined"), 3, 3, 2, 2) })
	t.Run("EarlyCopy", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg.Func("EarlyCopy")); err == nil || !strings.Contains(err.Error(), "order.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Reset", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Reset"), 3, 3, 2, 2) })
	t.Run("Relay", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Relay"), 11, 20, 10, 10) })
	t.Run("Lanes", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Lanes"), 3, 4, 2, 2) })
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, dir, "TestOperandOrderModels", "TestOperandOrder", "TestShared", "TestCaseIsolation", "TestCaseDeclared", "TestCasePush")
	})
	t.Run("FreshGlobals", func(t *testing.T) {
		fn := pkg.Func("FromInit")
		a, err := analyze(fn, ModelConfig{FreshGlobals: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := emitFixed(fn, &a); err == nil || !strings.Contains(err.Error(), "declared.go:") {
			t.Fatalf("missing initialization diagnostic: %v", err)
		}
	})
	t.Run("ActorOnly", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("ActorOnly"), 2, 48, 47, 47) })
	t.Run("Before", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Before"), 2, 48, 47, 47) })
	t.Run("HelperOnly", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("HelperOnly"), 9, 198, 190, 283) })
	t.Run("Declared", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("Declared"), 10, 17, 8, 9) })
	for _, name := range []string{"Composite", "Imported", "FromInit"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") && !strings.Contains(err.Error(), "declared.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedGlobal(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct {
		name  string
		setup *ssa.Function
	}{
		{"TestZeroGlobal", fixtureSetup(t, pkg.Func("TestZeroGlobal"), "")},
		{"TestGlobalCallbacks", pkg.Func("checkGlobalCallbacks")},
		{"TestGlobalBoxedLibraryCall", pkg.Func("readBoxedLibraryGlobal")},
		{"TestGlobalNestedPrint", pkg.Func("readNestedPrintGlobal")},
		{"TestGlobalAddressableElements", pkg.Func("checkAddressableElements")},
		{"TestGlobalPromotedField", pkg.Func("checkPromotedField")},
		{"TestGlobalDecodedMap", pkg.Func("checkDecodedMap")},
		{"TestGlobalAddressOrder/value first", fixtureSetup(t, pkg.Func("TestGlobalAddressOrder"), "value first")},
		{"TestGlobalAddressOrder/address first", fixtureSetup(t, pkg.Func("TestGlobalAddressOrder"), "address first")},
	} {
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, dir, tc.setup, 1, 1, 1, 1) })
	}
	t.Run("TestNativeGlobal", func(t *testing.T) {
		fn := pkg.Func("countNativeAttempts")
		compareFixedFixture(t, dir, "_checks/global_replay.go", fixedWithModel(t, fn), fn)
	})
	// A test can change the initial value through a helper or an
	// importing package's initializer. Neither is reproducible.
	for _, name := range []string{"TestTestWritesGlobalThroughHelper", "TestImporterInitGlobal"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(fixtureSetup(t, pkg.Func(name), "")); err == nil {
				t.Fatal("accepted a global with an outside writer")
			}
		})
	}
}
