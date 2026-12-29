package schedtest

import (
	"bytes"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestFixedSetup(t *testing.T) {
	const dir = "internal/ssac/testdata/setupcase"
	pkg := fixturePackage(dir)
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestSetupShared") })
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Bindings", 15, 32, 18, 24},
		{"Branches", 35, 66, 33, 90},
		{"Views", 3, 4, 2, 2},
		{"DistinctViews", 3, 4, 2, 2},
		{"DistinctRecords", 3, 4, 2, 2},
		{"Channels", 24, 40, 17, 70},
		{"Rotate", 1, 1, 1, 1},
		{"Width", 1, 1, 1, 1},
		{"Nested", 1, 1, 1, 1},
		{"ZeroGlobal", 1, 1, 1, 1},
		{"TrueGlobal", 3, 4, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg(t).Func(tc.name)
			// Each specialization shares the source program with subsequent
			// model analysis and emission, even for repeated closure creation.
			before, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkFixedGraph(t, dir, fn, tc.states, tc.steps, tc.runs, tc.all)
			after, err := compileFixedSetup(fn)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("unstable setup emission: %v", err)
			}
		})
	}
	for _, name := range []string{"Endless", "OverBudget", "Large", "BadGroup", "Divide", "Bounds", "Taken", "Unknown"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("ConcurrentExplore", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestConcurrentExplore"), ""), 255, 486, 237, 34650)
	})
}

func TestFixedSetupReplay(t *testing.T) {
	fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestLoopFieldChanges"), "")
	compareFixedFixture(t, modelDir, "_checks/setup_replay.go", fixedWithModel(t, fn), fn)
}

func TestFixedSetupCallback(t *testing.T) {
	const dir = "internal/ssac/testdata/setupcallback"
	pkg := fixturePackage(dir)
	t.Run("Distinct", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Distinct"), 8, 27, 20, 72) })
	t.Run("Loop", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Loop"), 8, 24, 17, 54) })
	t.Run("Pause", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Pause"), 4, 5, 2, 2) })
	t.Run("Captured", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Captured"), 2, 5, 4, 4) })
	t.Run("CapturedLoop", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("CapturedLoop"), 8, 21, 14, 36) })
	t.Run("PollTwice", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("PollTwice"), 4, 7, 4, 4) })
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, dir, "TestCaseCallbacks", "TestShared")
	})
	for _, name := range []string{"Mutable", "ActorStore", "Escaped", "UnknownCapture", "Blocking", "Dynamic", "Nil", "Foreign"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedSetupCaptureModel(t *testing.T) {
	pkg := fixturePackage(modelDir)
	t.Run("FusedClose", func(t *testing.T) { checkFixedGraph(t, modelDir, pkg(t).Func("fusedClose"), 16, 24, 9, 16) })
	for name, row := range map[string]string{"Load": "load then close", "CAS": "failed CAS then close"} {
		t.Run(name, func(t *testing.T) {
			fn := fixtureSetup(t, pkg(t).Func("TestLitmus"), row)
			compareFixedFixture(t, modelDir, "_checks/litmus_replay.go", fixedWithModel(t, fn), fn)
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
	const dir = "internal/ssac/testdata/setupglobal"
	pkg := fixturePackage(dir)
	t.Run("Joined", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Joined"), 3, 3, 2, 2) })
	t.Run("EarlyCopy", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg(t).Func("EarlyCopy")); err == nil || !strings.Contains(err.Error(), "order.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Reset", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Reset"), 3, 3, 2, 2) })
	t.Run("Relay", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Relay"), 11, 20, 10, 10) })
	t.Run("Lanes", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Lanes"), 3, 4, 2, 2) })
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, dir, "TestOperandOrderModels", "TestOperandOrder", "TestShared", "TestCaseIsolation", "TestCaseDeclared", "TestCasePush")
	})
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
	t.Run("ActorOnly", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("ActorOnly"), 2, 48, 47, 47) })
	t.Run("Before", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Before"), 2, 48, 47, 47) })
	t.Run("HelperOnly", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("HelperOnly"), 9, 198, 190, 283) })
	t.Run("Declared", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Declared"), 10, 17, 8, 9) })
	for _, name := range []string{"Composite", "Imported", "FromInit"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") && !strings.Contains(err.Error(), "declared.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedGlobal(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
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
		t.Run(tc.name, func(t *testing.T) { checkFixedGraph(t, modelDir, tc.setup, 1, 1, 1, 1) })
	}
	t.Run("TestNativeGlobal", func(t *testing.T) {
		fn := pkg.Func("countNativeAttempts")
		compareFixedFixture(t, modelDir, "_checks/global_replay.go", fixedWithModel(t, fn), fn)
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

func TestFixedSetupHelper(t *testing.T) {
	const dir = "internal/ssac/testdata/setuphelper"
	pkg := fixturePackage(dir)
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
	for _, name := range []string{"Distinct", "Shared", "Constructors", "ReturnedArgument"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg(t).Func(name)
			before, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkFixedGraph(t, dir, fn, 8, 12, 5, 6)
			after, err := compileFixedSetup(fn)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("unstable setup emission: %v", err)
			}
		})
	}
	t.Run("Branch", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Branch"), 1, 1, 1, 1) })
	t.Run("Receivers", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Receivers"), 15, 24, 10, 20) })
	t.Run("Modes", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Modes"), 21, 32, 13, 31) })
	for _, name := range []string{
		"Mutable", "CapturedStore", "Recursive", "Nil",
		"ReboundResult", "ReboundResultInActor", "NilResult",
		"Lookalike", "Closure", "Rebound", "ReboundInActor", "NilReceiver", "WrongReceiver",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedSetupHelperModel(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	setups := pkg.Func("TestWriterMutexWindows")
	t.Run("Lock", func(t *testing.T) { checkFixedGraph(t, modelDir, fixtureSetup(t, setups, "Lock"), 49, 77, 29, 149) })
	t.Run("TryLock", func(t *testing.T) { checkFixedGraph(t, modelDir, fixtureSetup(t, setups, "TryLock"), 56, 88, 34, 152) })
	for _, name := range []string{"fusedUnlock", "fusedDeferredUnlock", "fusedWriteUnlock"} {
		t.Run(name, func(t *testing.T) { checkFixedGraph(t, modelDir, pkg.Func(name), 20, 29, 11, 23) })
	}
	t.Run("fusedReadUnlock", func(t *testing.T) { checkFixedGraph(t, modelDir, pkg.Func("fusedReadUnlock"), 24, 35, 13, 31) })
}

func TestFixedSetupLock(t *testing.T) {
	const dir = "internal/ssac/testdata/setuplock"
	pkg := fixturePackage(dir)
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
	t.Run("Publish", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Publish"), 12, 20, 9, 16) })
	t.Run("Branch", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Branch"), 11, 18, 8, 16) })
	t.Run("Fresh", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Fresh"), 24, 50, 27, 80) })
	t.Run("Overlap", func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func("Overlap"), 27, 50, 24, 55) })
	t.Run("Store", func(t *testing.T) {
		fn := pkg(t).Func("Store")
		checkFixedGraph(t, dir, fn, 7, 9, 3, 3)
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
	})
	for _, name := range []string{
		"Conflict", "Group", "Repeated", "Duplicate", "Joined",
		"WrongRead", "WrongWrite", "Different", "Blocked", "TwoReaders", "SetupTry", "Loop", "Lanes",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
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

func TestFixedReaderOwner(t *testing.T) {
	const dir = "internal/ssac/testdata/readerowner"
	pkg := fixturePackage(dir)
	t.Run("SharedMemory", func(t *testing.T) { runGoTests(t, dir, "TestShared") })
	t.Run("Run", func(t *testing.T) {
		runGoTests(t, dir, "TestCaseReaderOwner")
	})
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Grouped", 55, 122, 68, 492},
		{"Nested", 15, 27, 13, 22},
		{"Gap", 26, 43, 18, 86},
		{"Stranded", 51, 114, 64, 448},
		{"Store", 9, 12, 4, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, dir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
}

func TestCompiledSilentRoot(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("SilentRoot")
	code := frameCode(t, fn, pkg.Func("silentRoot"))
	checkFixedFixture(t, structDir, "_checks/silent_root.go", code)
	checkCompiledGraph(t, structDir, fn, code, 6, 7, 3, 3, 0)
	checkFixedGraph(t, structDir, fn, 6, 7, 3, 3)
}
