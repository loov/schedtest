package schedtest

import (
	"strings"
	"testing"
)

func TestFixedSetupGlobal(t *testing.T) {
	// The receive must complete before reading the other operand.
	t.Run("OperandOrder", func(t *testing.T) {
		const dir = "internal/modeltest"
		pkg := loadTestPackage(t, dir)
		checkFixedGraph(t, dir, pkg.Func("TestOperandOrderActors").AnonFuncs[1], 7, 10, 4, 5)
		fn := pkg.Func("TestOperandOrderCondition").AnonFuncs[0]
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
		name string
		i    int
	}{
		{"TestZeroGlobal", 0},
		{"TestGlobalCallbacks", 4},
		{"TestGlobalBoxedLibraryCall", 0},
		{"TestGlobalNestedPrint", 3},
		{"TestGlobalAddressableElements", 2},
		{"TestGlobalPromotedField", 2},
		{"TestGlobalDecodedMap", 3},
		{"TestGlobalAddressOrder", 0},
		{"TestGlobalAddressOrder", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, pkg.Func(tc.name).AnonFuncs[tc.i], 1, 1, 1, 1)
		})
	}
	t.Run("TestNativeGlobal", func(t *testing.T) {
		fn := pkg.Func("TestNativeGlobal").AnonFuncs[0]
		compareFixedFixture(t, dir, "globalreplay", fixedWithModel(t, fn), fn)
	})
	// A test can change the initial value through a helper or an
	// importing package's initializer. Neither is reproducible.
	for _, name := range []string{"TestTestWritesGlobalThroughHelper", "TestImporterInitGlobal"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name).AnonFuncs[0]); err == nil {
				t.Fatal("accepted a global with an outside writer")
			}
		})
	}
}
