package schedtest

import (
	"bytes"
	_ "embed"
	"strings"
	"testing"
)

//go:embed internal/modeltest/_checks/global_replay.go
var probeGlobalReplay []byte

//go:embed internal/modeltest/_checks/litmus_replay.go
var probeLitmusReplay []byte

//go:embed internal/modeltest/_checks/setup_replay.go
var probeSetupReplay []byte

// Managed and fixed emission share the same SSA. Repeated closure
// creation and calls to setup helpers must leave that program intact.
func TestStableSetupEmission(t *testing.T) {
	for _, name := range []string{"setupcase", "setuphelper"} {
		t.Run(name, func(t *testing.T) {
			pkg := loadTestPackage(t, "internal/compilertest/"+name)
			for _, fn := range setupRoots(pkg) {
				if fn.Parent() != nil || len(fn.Params) != 1 {
					continue
				}
				t.Run(fn.Name(), func(t *testing.T) {
					before, firstErr := compileFixedSetup(fn)
					managedReference(t, fn)
					after, secondErr := compileFixedSetup(fn)
					if (firstErr == nil) != (secondErr == nil) || !bytes.Equal(before, after) {
						t.Fatalf("unstable setup emission: before %v, after %v", firstErr, secondErr)
					}
				})
			}
		})
	}
}

func TestFixedConcurrentExplore(t *testing.T) {
	checkFixedGraph(t, modelDir, fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestConcurrentExplore"), ""), 255, 486, 237, 34650)
}

func TestFixedSetupReplay(t *testing.T) {
	fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestLoopFieldChanges"), "")
	compareFixedFixture(t, modelDir, probeSetupReplay, fixedWithModel(t, fn), fn)
}

func TestFixedSetupCaptureModel(t *testing.T) {
	pkg := fixturePackage(modelDir)
	t.Run("FusedClose", func(t *testing.T) { checkFixedGraph(t, modelDir, pkg(t).Func("fusedClose"), 16, 24, 9, 16) })
	for name, row := range map[string]string{"Load": "load then close", "CAS": "failed CAS then close"} {
		t.Run(name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg(t).Func("TestLitmus"), row)
			compareFixedFixture(t, modelDir, probeLitmusReplay, fixedWithModel(t, fn), fn)
		})
	}
}

func TestFixedSetupGlobal(t *testing.T) {
	// The receive must complete before reading the other operand.
	t.Run("OperandOrder", func(t *testing.T) {
		pkg := loadTestPackage(t, modelDir)
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg.Func("TestOperandOrderActors"), "global"), 7, 10, 4, 5)
		fn := fixtureSetup(t, pkg.Func("TestOperandOrderCondition"), "")
		a, err := analyzeFixture(fn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := emitFixed(fn, &a); err == nil || !strings.Contains(err.Error(), "operand_order_test.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	const dir = "internal/compilertest/setupglobal"
	pkg := fixturePackage(dir)
	t.Run("FreshGlobals", func(t *testing.T) {
		fn := pkg(t).Func("FromInit")
		a, err := analyze(fn, ModelConfig{FreshGlobals: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := emitFixed(fn, &a); err == nil || !strings.Contains(err.Error(), "declared.go:") {
			t.Fatalf("missing initialization diagnostic: %v", err)
		}
	})
}

func TestFixedGlobal(t *testing.T) {
	one := graph(1, 1, 1, 1)
	runModelProbes(t, []modelProbe{
		{"TestZeroGlobal", "TestZeroGlobal", "", one},
		{"TestGlobalCallbacks", "checkGlobalCallbacks", "", one},
		{"TestGlobalBoxedLibraryCall", "readBoxedLibraryGlobal", "", one},
		{"TestGlobalNestedPrint", "readNestedPrintGlobal", "", one},
		{"TestGlobalAddressableElements", "checkAddressableElements", "", one},
		{"TestGlobalPromotedField", "checkPromotedField", "", one},
		{"TestGlobalDecodedMap", "checkDecodedMap", "", one},
		{"TestGlobalAddressOrder/value first", "TestGlobalAddressOrder", "value first", one},
		{"TestGlobalAddressOrder/address first", "TestGlobalAddressOrder", "address first", one},
	})
}

func TestFixedGlobalWrites(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	t.Run("TestNativeGlobal", func(t *testing.T) {
		fn := pkg.Func("countNativeAttempts")
		compareFixedFixture(t, modelDir, probeGlobalReplay, fixedWithModel(t, fn), fn)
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

func TestFixedSetupHelperModel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"Lock", "TestWriterMutexWindows", "Lock", graph(49, 77, 29, 149)},
		{"TryLock", "TestWriterMutexWindows", "TryLock", graph(56, 88, 34, 152)},
		modelGraph("fusedUnlock", 20, 29, 11, 23),
		modelGraph("fusedDeferredUnlock", 20, 29, 11, 23),
		modelGraph("fusedWriteUnlock", 20, 29, 11, 23),
		modelGraph("fusedReadUnlock", 24, 35, 13, 31),
	})
}

func TestFixedStoreWithLockOrder(t *testing.T) {
	fn := loadTestPackage(t, "internal/compilertest/setuplock").Func("Store")
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	// Model a package with a lock order. A foreign release can
	// now park after Store even without a try-lock.
	a.holders = true
	if _, err := emitFixed(fn, &a); err != nil {
		t.Fatal(err)
	}
}

func TestFixedSetupLockModel(t *testing.T) {
	pkg := fixturePackage(modelDir)
	t.Run("tryBehindWriter", func(t *testing.T) {
		// This package declares a lock order, so the model tracks
		// holders. Releasing an anonymous setup read lock while a
		// second reader holds it offers a choice of which to drop.
		fn := pkg(t).Func("tryBehindWriter")
		a, err := analyze(fn, ModelConfig{})
		if err != nil {
			t.Fatal(err)
		}
		if !a.holders {
			t.Fatal("expected holder tracking")
		}
		checkFixedGraph(t, modelDir, fn, 143, 310, 168, 17945)
	})
	t.Run("TestWriterMutexWindows", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestWriterMutexWindows"), "Unlock"), 17, 24, 8, 12)
	})
	t.Run("TestAnnouncedWriter", func(t *testing.T) {
		// The setup reader and the extra TryRLock are released by
		// the same actor, so there is no choice of another holder.
		checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestAnnouncedWriter"), ""), 21, 29, 9, 15)
	})
}
