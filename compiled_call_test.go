package schedtest

import (
	"strings"
	"testing"
)

func TestFixedCalls(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Multi", 20, 23, 4, 4},
		{"Ignored", 19, 25, 7, 8},
		{"BranchCalls", 101, 164, 67, 428},
		{"BranchLoop", 10, 13, 4, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, structDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}

	for _, name := range []string{"UnboundedCall", "LargeCall", "ConditionalDefer"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "calls.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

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

func TestFixedRecursive(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, name := range []string{"BadDepth", "TooDeep", "Mutual", "Increasing"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "recursive.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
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

func TestFixedClosures(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, name := range []string{"SharedClosure", "nilClosureResult", "closureInLoop", "replaceActor", "writeActor", "leakActor"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "closures.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedRecordResults(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Records", 11, 14, 4, 4},
		{"RecordClosure", 4, 5, 2, 2},
		{"RecordLoop", 3, 3, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, structDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"BranchWrite", "EscapeField", "RecordPointer", "RecordAlias"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "returns.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedCallback(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"Callback", 6, 7, 2, 2},
		{"GuardedCallback", 3, 4, 2, 2},
		{"SelectedCallback", 4, 5, 2, 2},
		{"WrappedCallback", 8, 9, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, structDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{"ReplaceCallback", "EscapeCallback", "NilCallback"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "callback.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("Unused", func(t *testing.T) {
		fn := loadTestPackage(t, modelDir).Func("unusedLogCallback")
		checkFixedGraph(t, modelDir, fn, 1, 1, 1, 1)
	})
}

func TestFixedHelperFlow(t *testing.T) {
	const dir = "internal/compilertest/helperflow"
	pkg := fixturePackage(dir)
	for _, name := range []string{"Loop", "Repeated"} {
		t.Run(name, func(t *testing.T) { checkFixedGraph(t, dir, pkg(t).Func(name), 8, 12, 5, 6) })
	}
	for _, name := range []string{"Taken", "Dynamic", "Endless", "OverBudget"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedInterfaceCall(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"InterfaceCall", 10, 13, 4, 4},
		{"DirectInterface", 4, 5, 2, 2},
		{"BranchReceiver", 9, 11, 3, 3},
		{"BranchCopies", 12, 15, 4, 4},
		{"ThreeReceivers", 8, 10, 3, 3},
		{"FiveReceivers", 17, 26, 10, 10},
		{"ThreeCallbacks", 8, 10, 3, 3},
		{"ForwardReceiver", 12, 15, 4, 4},
		{"DirectForward", 6, 7, 2, 2},
		{"ClosureForward", 4, 5, 2, 2},
		{"HelperReceiver", 10, 11, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkFixedGraph(t, structDir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	for _, name := range []string{
		"NilInterface", "PointerInterface", "ReadInterface", "PartialSwitch", "PointerSwitch",
		"CapturedReceiver", "LoopReceiver", "ReadForward", "PointerForward", "LoopForward",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "interface.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedLocalClosures(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("LocalClosures")
	checkFixedGraph(t, structDir, fn, 51, 104, 55, 280)
	code := frameCode(t, fn, pkg.Func("pausedElement"))
	checkCompiledGraph(t, structDir, fn, code, 51, 104, 55, 280, 0)

	for _, name := range []string{"ReplaceLocalView", "RedirectLocalPointer", "LateLocalPointer"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "local_closure_test.go:") {
			t.Fatalf("%s: expected source diagnostic for reassigned capture, got %v", name, err)
		}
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
			compareFixedFixture(t, modelDir, "_checks/receiver_push.go", fixedWithModel(t, fn), fn)
		})
	}
}

func TestFixedViewCallbacks(t *testing.T) {
	pkg := loadTestPackage(t, structDir)
	fn := pkg.Func("ViewCallbacks")
	checkFixedGraph(t, structDir, fn, 60, 122, 64, 280)
	code := frameCode(t, fn, pkg.Func("pausedElement"))
	checkCompiledGraph(t, structDir, fn, code, 60, 122, 64, 280, 0)
	for _, name := range []string{"ReplaceView", "RedirectPointer"} {
		if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "view_closure_test.go:") {
			t.Fatalf("%s: expected source diagnostic for reassigned capture, got %v", name, err)
		}
	}
}
