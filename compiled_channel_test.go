package schedtest

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCompiledChannelSchedules records the scheduling semantics a compiled
// channel operation must match. The saved plan needs its own build
// because its constructor and state are private to the example.
func TestCompiledChannelSchedules(t *testing.T) {
	const dir = "examples/selectcase"
	src, err := os.ReadFile(filepath.Join(dir, "_checks/channels.go"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	addExamplePlan(t, dir, files)
	pkg := loadTestPackage(t, dir)
	addManagedReference(t, dir, files, pkg.Func("JobResult"), pkg.Func("QueuedResult"), pkg.Func("Stream"))
	bin := buildMachineTest(t, dir, src, files)
	t.Log(requireTest(t, dir, bin, "TestChannelSchedules"))
}

func TestFixedChannel(t *testing.T) {
	const examples = "examples/selectcase"
	for _, dir := range []string{examples, selectDir} {
		pkg := fixturePackage(dir)
		for _, tc := range []struct {
			path, name               string
			states, steps, runs, all int
		}{
			{examples, "Stream", 22, 34, 13, 122},
			{examples, "JobResult", 18, 32, 16, 39},
			{examples, "QueuedResult", 20, 33, 16, 39},
			{selectDir, "Signals", 18, 28, 11, 32},
			{selectDir, "Relay", 23, 44, 22, 152},
			{selectDir, "Pair", 9, 12, 5, 8},
			{selectDir, "Poll", 22, 35, 16, 28},
			{selectDir, "Closed", 4, 5, 2, 2},
			{selectDir, "Drain", 20, 32, 13, 39},
			{selectDir, "Deliver", 9, 12, 4, 6},
		} {
			if tc.path != dir {
				continue
			}
			t.Run(tc.name, func(t *testing.T) {
				checkFixedGraph(t, dir, pkg(t).Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
			})
		}
	}
}

func TestFixedChannelLimits(t *testing.T) {
	pkg := loadTestPackage(t, selectDir)
	for _, name := range []string{"MixedClose", "LoopClose", "Records", "Both", "CloseFirst", "Twice", "Later", "Rebind", "ReboundAlias", "AliasClose", "Missing", "Pointers"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	code, err := compileFixedSetup(pkg.Func("Stuck"))
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, selectDir, "_checks/stuck.go", code)
}

func TestFixedChannelReplay(t *testing.T) {
	fn := loadTestPackage(t, selectDir).Func("Snapshot")
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	compareFixedFixture(t, selectDir, "_checks/channel_replay.go", code, fn)
}

func TestFixedPanic(t *testing.T) {
	pkg := loadTestPackage(t, selectDir)
	checkFixedGraph(t, selectDir, pkg.Func("RecoverPanic"), 1, 1, 1, 1)
	checkFixedGraph(t, selectDir, pkg.Func("HelperRecover"), 2, 2, 1, 1)
	checkFaultArms(t, selectDir, pkg.Func("DivideDefer"), 0, "s.W0")
	for _, name := range []string{"PointerPanic", "BoxedPanic", "RecoverBuiltin", "helperPointerPanic", "MethodPanic"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "panic.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	for _, name := range []string{"ScalarPanic", "UserPanic", "HelperPanic", "ClosurePanic", "PanicOnly"} {
		t.Run(name, func(t *testing.T) {
			fn := pkg.Func(name)
			code, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			code = append(code, "\nvar setupSSA = "+name+"\n"...)
			compareFixedFixture(t, selectDir, "_checks/panic.go", code, fn)
		})
	}
}

func TestFixedChannelAliases(t *testing.T) {
	pkg := fixturePackage(selectDir)
	t.Run("Alias", func(t *testing.T) {
		checkFixedGraph(t, selectDir, pkg(t).Func("Alias"), 6, 8, 3, 4)
		checkSharedLoop(t, selectDir, pkg(t).Func("Alias"), 11, 16, 6, 12)
	})
	t.Run("Directional", func(t *testing.T) {
		checkFixedGraph(t, selectDir, pkg(t).Func("Directional"), 63, 160, 98, 1750)
		checkSharedLoop(t, selectDir, pkg(t).Func("Directional"), 195, 560, 366, 0)
	})
	t.Run("LateChannel", func(t *testing.T) {
		checkFixedGraph(t, selectDir, pkg(t).Func("LateChannel"), 2, 2, 1, 1)
		checkSharedLoop(t, selectDir, pkg(t).Func("LateChannel"), 3, 3, 1, 1)
	})
}

func TestFixedInitialChannel(t *testing.T) {
	pkg := fixturePackage(selectDir)
	t.Run("Initial", func(t *testing.T) {
		checkFixedGraph(t, selectDir, pkg(t).Func("Initial"), 5, 5, 1, 1)
	})
	for _, name := range []string{"FullSetup", "BlockedSetup", "ClosedSetup", "ClosedTwiceSetup", "SendAfterSetup", "CloseAfterSetup"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "initial.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	t.Run("Boundary", func(t *testing.T) {
		runGoTests(t, selectDir, "TestInitialShared", "TestCaseInitial")
		runGoTests(t, caseDir, "TestPrefillSize")
	})
	m := fixturePackage(modelDir)
	t.Run("TestSelectCannotPark", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestSelectCannotPark"), ""), 8, 12, 5, 6)
	})
	for _, name := range []string{"TestSelectVariants", "TestNativeImplicitChoice"} {
		t.Run(name, func(t *testing.T) {
			fn := fixtureSetup(t, m(t).Func(name), "")
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst firstFailsSSA=%t\n", name == "TestNativeImplicitChoice")
			compareFixedFixture(t, modelDir, "_checks/initial_panic.go", code, fn)
		})
	}
}

func TestFixedNilChannel(t *testing.T) {
	pkg := fixturePackage(selectDir)
	t.Run("Limits", func(t *testing.T) {
		if _, err := compileFixedSetup(pkg(t).Func("DisabledPointer")); err == nil || !strings.Contains(err.Error(), "nil.go:") {
			t.Fatalf("missing source diagnostic: %v", err)
		}
	})
	t.Run("Boundary", func(t *testing.T) {
		runGoTests(t, selectDir, "TestDisabledShared", "TestDisabled")
	})
	t.Run("Disabled", func(t *testing.T) {
		checkFixedGraph(t, selectDir, pkg(t).Func("Disabled"), 4, 5, 2, 2)
	})
	m := fixturePackage(modelDir)
	t.Run("TestChannels", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestChannels"), ""), 14, 20, 7, 12)
	})
	t.Run("TestBufferedHandoff", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestBufferedHandoff"), "full"), 19, 30, 12, 25)
	})
}
