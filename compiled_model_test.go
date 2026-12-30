package schedtest

import (
	"bytes"
	_ "embed"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestSnapshotInline(t *testing.T) {
	runModelProbes(t, []modelProbe{
		modelGraph("TestNarrowIntegers", 1, 1, 1, 1),
		modelGraph("TestLiveRegisters", 7, 8, 2, 2),
		modelGraph("TestPhiMoves", 9, 13, 5, 5),
		modelGraph("TestBranchResult", 11, 13, 3, 3),
		modelGraph("TestRegisterInputs", 4, 5, 2, 2),
		modelGraph("TestNonblockingSelect", 8, 12, 5, 6),
		{"TestBufferedHandoff", "TestBufferedHandoff", "empty", graph(12, 18, 7, 11)},
		modelGraph("TestIndependentSlots", 26, 54, 29, 90),
		modelGraph("TestPlainActors", 26, 54, 29, 90),
		{"TestDependencies", "TestDependencies", "channel", graph(11, 17, 7, 11)},
		modelGraph("TestAliasMethod", 1, 1, 1, 1),
		modelGraph("TestProtectedMemory", 8, 12, 5, 6),
		modelGraph("TestClosureRelocation", 3, 3, 1, 1),
		modelGraph("TestIntegralConstants", 1, 1, 1, 1),
		modelGraph("unusedLogCallback", 1, 1, 1, 1),
	})
}

func TestSnapshotFormat(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"Errno", "TestGoBehavior", "fmt formats an errno with its verb", graph(1, 1, 1, 1)},
		{"WrongVerb", "TestGoBehavior", "fmt names a named type in a verb error", graph(1, 1, 1, 1)},
		{"Extra", "TestGoBehavior", "fmt names a named type without a verb", graph(1, 1, 1, 1)},
	})
}

func TestSnapshotScript(t *testing.T) {
	tests := fixturePackage(modelDir)
	for _, name := range []string{"TestScriptPredicates", "TestScriptInitialPredicate", "TestScriptGeneratedPredicate", "TestScriptEntryLabel", "TestAmbiguousNames"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileSnapshot(fixtureSetup(t, tests(t).Func(name), "")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSnapshotProgress(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"TestEventuallyReadOnly", "TestEventuallyReadOnly", "", snapshotProbe("ReadOnly", "changed shared state")},
		{"TestEventuallyRejectsNotification", "TestEventuallyRejectsNotification", "", snapshotProbe("ReadOnly", "condition operation in read-only check")},
		{"TestReplayNativeChecks", "TestReplayNativeChecks", "", pairedProbe("Progress", false)},
		{"TestMutableGlobalRace", "TestMutableGlobalRace", "", pairedProbe("Progress", false)},
		{"TestReplayNativeStutter", "TestReplayNativeStutter", "", pairedProbe("Progress", true)},
		{"Case", "TestEventually", "", snapshotProbe("Eventually")},
	})
}

//go:embed internal/modeltest/_checks/receiver_push.go
var probeReceiverPush []byte

func TestSnapshotModelCalls(t *testing.T) {
	pkg := fixturePackage(modelDir)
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
			if _, err := compileSnapshot(fn); !diagnosticAt(err, "channel_test.go", 0) {
				t.Fatalf("missing modeled call diagnostic: %v", err)
			}
		})
	}
}

func TestSnapshotUnusedReceiver(t *testing.T) {
	modelPkg := fixturePackage(modelDir)
	for _, row := range []string{"printedCount", "loggedCount", "helpedCount", "readCount", "comparedCount", "assertedCount"} {
		t.Run("TestGlobalPrinted/"+row, func(t *testing.T) {
			fn := fixtureSetup(t, modelPkg(t).Func("TestGlobalPrinted"), row)
			compareSnapshotFixture(t, modelDir, probeReceiverPush, snapshotWithReference(t, fn), fn)
		})
	}
}

func TestCompiledLocalCase(t *testing.T) {
	// Require the source diagnostics from snapshot generation separately.
	// Run can use managed frames for both of these cases.
	setups := loadTestPackage(t, caseDir).Func("frameCases").AnonFuncs
	if len(setups) != 2 {
		t.Fatal("expected two frame cases")
	}
	for _, setup := range setups {
		if _, err := compileSnapshot(setup); !diagnosticAt(err, "local_test.go", 0) {
			t.Errorf("%s: missing typed layout diagnostic: %v", setup, err)
		}
	}
}

//go:embed internal/modeltest/_checks/global_replay.go
var probeGlobalReplay []byte

//go:embed internal/modeltest/_checks/setup_replay.go
var probeSetupReplay []byte

// Managed frames and typed snapshots share the same SSA. Repeated closure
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
					before, firstErr := compileSnapshot(fn)
					managedReference(t, fn)
					after, secondErr := compileSnapshot(fn)
					if (firstErr == nil) != (secondErr == nil) || !bytes.Equal(before, after) {
						t.Fatalf("unstable setup emission: before %v, after %v", firstErr, secondErr)
					}
				})
			}
		})
	}
}

func TestSnapshotConcurrentExplore(t *testing.T) {
	checkSnapshotGraph(t, modelDir, fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestConcurrentExplore"), ""), 255, 486, 237, 34650)
}

func TestSnapshotSetupReplay(t *testing.T) {
	fn := fixtureSetup(t, loadTestPackage(t, modelDir).Func("TestLoopFieldChanges"), "")
	compareSnapshotFixture(t, modelDir, probeSetupReplay, snapshotWithReference(t, fn), fn)
}

func TestSnapshotSetupCaptureModel(t *testing.T) {
	// Closing before stop checks the channel keeps quiet false.
	closeFirst := pairedProbe("Litmus", "0,0,1,1,1,1,0,0", "0,0,0,0,1,1,1")
	runModelProbes(t, []modelProbe{
		{"FusedClose", "fusedClose", "", graph(16, 24, 9, 16)},
		{"Load", "TestLitmus", "load then close", closeFirst},
		{"CAS", "TestLitmus", "failed CAS then close", closeFirst},
	})
}

func TestSnapshotSetupGlobal(t *testing.T) {
	// The receive must complete before reading the other operand.
	t.Run("OperandOrder", func(t *testing.T) {
		pkg := loadTestPackage(t, modelDir)
		checkSnapshotGraph(t, modelDir, fixtureSetup(t, pkg.Func("TestOperandOrderActors"), "global"), 7, 10, 4, 5)
		fn := fixtureSetup(t, pkg.Func("TestOperandOrderCondition"), "")
		a, err := analyzeFixture(fn)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := emitSnapshot(fn, &a); !diagnosticAt(err, "operand_order_test.go", 0) {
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
		if _, err := emitSnapshot(fn, &a); !diagnosticAt(err, "declared.go", 0) {
			t.Fatalf("missing initialization diagnostic: %v", err)
		}
	})
}

func TestSnapshotGlobal(t *testing.T) {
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

func TestSnapshotGlobalWrites(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	t.Run("TestNativeGlobal", func(t *testing.T) {
		fn := pkg.Func("countNativeAttempts")
		compareSnapshotFixture(t, modelDir, probeGlobalReplay, snapshotWithReference(t, fn), fn)
	})
	// A test can change the initial value through a helper or an
	// importing package's initializer. Neither is reproducible.
	for _, name := range []string{"TestTestWritesGlobalThroughHelper", "TestImporterInitGlobal"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileSnapshot(fixtureSetup(t, pkg.Func(name), "")); err == nil {
				t.Fatal("accepted a global with an outside writer")
			}
		})
	}
}

func TestSnapshotSetupHelperModel(t *testing.T) {
	runModelProbes(t, []modelProbe{
		{"Lock", "TestWriterMutexWindows", "Lock", graph(49, 77, 29, 149)},
		{"TryLock", "TestWriterMutexWindows", "TryLock", graph(56, 88, 34, 152)},
		modelGraph("fusedUnlock", 20, 29, 11, 23),
		modelGraph("fusedDeferredUnlock", 20, 29, 11, 23),
		modelGraph("fusedWriteUnlock", 20, 29, 11, 23),
		modelGraph("fusedReadUnlock", 24, 35, 13, 31),
	})
}

func TestSnapshotStoreWithLockOrder(t *testing.T) {
	fn := loadTestPackage(t, "internal/compilertest/setuplock").Func("Store")
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		t.Fatal(err)
	}
	// Model a package with a lock order. A foreign release can
	// now park after Store even without a try-lock.
	a.holders = true
	if _, err := emitSnapshot(fn, &a); err != nil {
		t.Fatal(err)
	}
}

func TestSnapshotSetupLockModel(t *testing.T) {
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
		checkSnapshotGraph(t, modelDir, fn, 143, 310, 168, 17945)
	})
	t.Run("TestWriterMutexWindows", func(t *testing.T) {
		checkSnapshotGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestWriterMutexWindows"), "Unlock"), 17, 24, 8, 12)
	})
	t.Run("TestAnnouncedWriter", func(t *testing.T) {
		// The setup reader and the extra TryRLock are released by
		// the same actor, so there is no choice of another holder.
		checkSnapshotGraph(t, modelDir, fixtureSetup(t, pkg(t).Func("TestAnnouncedWriter"), ""), 21, 29, 9, 15)
	})
}

func TestTypedValueMethods(t *testing.T) {
	for _, shared := range []bool{false, true} {
		closure := graph(4, 5, 2, 2)
		if shared {
			closure = graph(8, 9, 2, 2)
		}
		checkTyped(t, structDir, shared, []typedFixture{
			{"DirectInterface", graph(4, 5, 2, 2)},
			{"DirectForward", graph(6, 7, 2, 2)},
			{"ClosureForward", closure},
			{"HelperReceiver", graph(10, 11, 2, 2)},
			{"InterfaceCall", graph(10, 13, 4, 4)},
			{"BranchReceiver", graph(9, 11, 3, 3)},
			{"BranchCopies", graph(12, 15, 4, 4)},
			{"ThreeReceivers", graph(8, 10, 3, 3)},
			{"FiveReceivers", graph(17, 26, 10, 10)},
			{"ForwardReceiver", graph(12, 15, 4, 4)},
		})
	}
}

func TestTypedClosureResults(t *testing.T) {
	rejectTyped(t, structDir, "nilClosureResult", "ReplaceView", "RedirectPointer")
	checkTyped(t, structDir, false, []typedFixture{{"CounterPair", graph(10, 11, 2, 2)}, {"ViewCallbacks", graph(60, 122, 64, 280)}})
	checkTyped(t, structDir, true, []typedFixture{{"CounterPair", graph(38, 39, 2, 2)}, {"ViewCallbacks", graph(1359, 2720, 1363, 0)}})
}

func TestTypedLocalCaptures(t *testing.T) {
	checkTyped(t, structDir, false, []typedFixture{{"RepeatedLocalClosures", graph(6, 7, 2, 2)}, {"LocalClosures", graph(51, 104, 55, 280)}})
	checkTyped(t, structDir, true, []typedFixture{{"RepeatedLocalClosures", graph(63, 64, 2, 2)}, {"LocalClosures", graph(2044, 4090, 2048, 0)}})
	rejectTyped(t, structDir, "LateLocalPointer", "ReplaceLocalView", "RedirectLocalPointer")
}

func TestTypedSelectedCallbacks(t *testing.T) {
	for _, shared := range []bool{false, true} {
		checkTyped(t, "internal/compilertest/scalars", shared, []typedFixture{{"SelectCall", graph(5, 7, 3, 3)}})
	}
	checkTyped(t, structDir, false, []typedFixture{
		{"SelectedCallback", graph(4, 5, 2, 2)},
		{"ThreeCallbacks", graph(8, 10, 3, 3)},
		{"WrappedCallback", graph(8, 9, 2, 2)},
		{"SwitchClosure", graph(8, 9, 2, 2)},
	})
	checkTyped(t, structDir, true, []typedFixture{
		{"SelectedCallback", graph(10, 11, 2, 2)},
		{"ThreeCallbacks", graph(14, 16, 3, 3)},
		{"WrappedCallback", graph(46, 47, 2, 2)},
		{"SwitchClosure", graph(22, 23, 2, 2)},
	})
}

func TestTypedSetupCallbacks(t *testing.T) {
	checkTyped(t, setupCallbackDir, false, []typedFixture{
		{"Distinct", graph(8, 27, 20, 72)},
		{"PollTwice", graph(4, 7, 4, 4)},
		{"PollReady", graph(4, 5, 2, 2)},
		{"Loop", graph(8, 24, 17, 54)}, {"Pause", graph(4, 5, 2, 2)},
		{"Captured", graph(2, 5, 4, 4)}, {"CapturedLoop", graph(8, 21, 14, 36)},
	})
	checkTyped(t, setupCallbackDir, true, []typedFixture{
		{"Distinct", graph(15, 44, 30, 240)},
		{"PollTwice", graph(7, 10, 4, 4)},
		{"PollReady", graph(7, 8, 2, 2)},
	})
}

func TestTypedSetupBindings(t *testing.T) {
	checkTyped(t, setupCaseDir, false, []typedFixture{
		{"Bindings", graph(15, 32, 18, 24)},
		{"DistinctViews", graph(3, 4, 2, 2)},
		{"Width", graph(1, 1, 1, 1)},
	})
}

func TestTypedSetupHelpers(t *testing.T) {
	checkTyped(t, setupHelperDir, false, []typedFixture{
		{"Modes", graph(21, 32, 13, 31)},
		{"Branch", graph(1, 1, 1, 1)},
		{"Distinct", graph(8, 12, 5, 6)},
		{"PartialAlias", graph(7, 12, 6, 6)},
		{"Constructors", graph(8, 12, 5, 6)},
		{"Shared", graph(8, 12, 5, 6)},
		{"ReturnedArgument", graph(8, 12, 5, 6)},
	})
	checkTyped(t, setupHelperDir, true, []typedFixture{{"Modes", graph(31, 50, 21, 111)}})
}

func TestTypedChoices(t *testing.T) {
	checkTyped(t, "internal/compilertest/scalars", false, []typedFixture{{"Extrema", graph(5, 6, 3, 3)}})
	checkTyped(t, choicesDir, false, []typedFixture{
		{"computed", graph(4, 6, 3, 3)},
		{"mutableNames", graph(2, 2, 1, 1)},
		{"partialNames", graph(2, 2, 1, 1)},
		{"computedNames", graph(3, 3, 1, 1)},
		{"helperOptions", graph(4, 5, 2, 2)},
		{"snapshotOptions", graph(4, 7, 4, 4)},
		{"sharedOptions", graph(15, 40, 26, 320)},
		{"arrayOptions", graph(5, 7, 4, 4)},
		{"copyOptions", graph(3, 4, 2, 2)},
		{"arrayAcrossPause", graph(5, 6, 2, 2)},
		{"dynamicOptions", graph(5, 8, 5, 5)},
	})
	rejectTyped(t, choicesDir, "maybeEmpty", "emptyNames", "manyNames")
}

func TestTypedGlobals(t *testing.T) {
	checkTyped(t, "internal/compilertest/setupglobal", false, []typedFixture{
		{"Push", graph(3, 3, 1, 1)},
		{"Declared", graph(10, 17, 8, 9)},
		{"Reset", graph(3, 3, 2, 2)},
		{"Relay", graph(11, 20, 10, 10)},
		{"Lanes", graph(3, 4, 2, 2)},
		{"ActorOnly", graph(2, 48, 47, 47)},
		{"Before", graph(2, 48, 47, 47)},
		{"HelperOnly", graph(9, 198, 190, 283)},
	})
	checkTyped(t, "internal/compilertest/setupglobal", true, []typedFixture{{"Push", graph(19, 19, 1, 1)}})
}

func TestTypedUnusedCallback(t *testing.T) {
	checkTyped(t, modelDir, false, []typedFixture{{"unusedLogCallback", graph(1, 1, 1, 1)}})
}

func TestTypedContractStub(t *testing.T) {
	pkg := loadTestPackage(t, variantsDir)
	fn := pkg.Func("checkedLiteral").AnonFuncs[0]
	for _, shared := range []bool{false, true} {
		r := setupRequest{host: fn, shared: shared, specialize: true}
		got, err := r.layout(frameShapes{})
		if err != nil || got.snapshot != nil || got.rejection == nil {
			t.Errorf("shared=%t: want managed contract, got snapshot=%t, rejection %v, error %v", shared, got.snapshot != nil, got.rejection, err)
		}
	}
}

func TestTypedSetupLocks(t *testing.T) {
	pkg := loadTestPackage(t, modelDir)
	for _, tc := range []struct {
		fn                       *ssa.Function
		states, steps, runs, all int
	}{
		{pkg.Func("tryBehindWriter"), 143, 310, 168, 17945},
		{fixtureSetup(t, pkg.Func("TestWriterMutexWindows"), "Unlock"), 17, 24, 8, 12},
		{fixtureSetup(t, pkg.Func("TestAnnouncedWriter"), ""), 21, 29, 9, 15},
	} {
		t.Run(tc.fn.Name(), func(t *testing.T) {
			code, err := compileSnapshot(tc.fn)
			if err != nil {
				t.Fatal(err)
			}
			checkCompiledGraph(t, modelDir, tc.fn, appendModelFactory(tc.fn, code), tc.states, tc.steps, tc.runs, tc.all, 0)
		})
	}
}
