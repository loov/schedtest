package schedtest

import (
	_ "embed"
	"strings"
	"testing"
)

//go:embed internal/modeltest/_checks/receiver_push.go
var probeReceiverPush []byte

func TestFixedCalls(t *testing.T) {
	pkg := fixturePackage(structDir)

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
			compareFixedFixture(t, modelDir, probeReceiverPush, fixedWithModel(t, fn), fn)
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
