package schedtest

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"
)

//go:embed internal/compilertest/selectcase/_checks/channel_replay.go
var probeChannelReplay []byte

//go:embed examples/selectcase/_checks/channels.go
var probeChannels []byte

//go:embed internal/modeltest/_checks/initial_panic.go
var probeInitialPanic []byte

//go:embed internal/compilertest/selectcase/_checks/panic.go
var probePanic []byte

//go:embed internal/compilertest/selectcase/_checks/stuck.go
var probeStuck []byte

// TestCompiledChannelSchedules records the scheduling semantics a compiled
// channel operation must match. The saved plan needs its own build
// because its constructor and state are private to the example.
func TestCompiledChannelSchedules(t *testing.T) {
	const dir = "examples/selectcase"
	src := probeChannels
	files := map[string]string{}
	addExamplePlan(t, dir, files)
	pkg := loadTestPackage(t, dir)
	addManagedReference(t, dir, files, pkg.Func("JobResult"), pkg.Func("QueuedResult"), pkg.Func("Stream"))
	bin := buildMachineTest(t, dir, src, files)
	t.Log(requireTest(t, dir, bin, "TestChannelSchedules"))
}

func TestFixedChannel(t *testing.T) {
	const dir = "examples/selectcase"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Stream"), 22, 34, 13, 122)
	checkFixedGraph(t, dir, pkg.Func("JobResult"), 18, 32, 16, 39)
	checkFixedGraph(t, dir, pkg.Func("QueuedResult"), 20, 33, 16, 39)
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
	checkFixedFixture(t, selectDir, probeStuck, code)
}

func TestFixedChannelReplay(t *testing.T) {
	fn := loadTestPackage(t, selectDir).Func("Snapshot")
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	compareFixedFixture(t, selectDir, probeChannelReplay, code, fn)
}

func TestFixedPanic(t *testing.T) {
	pkg := loadTestPackage(t, selectDir)

	checkFaultArms(t, selectDir, pkg.Func("DivideDefer"), 0, lockW0)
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
			compareFixedFixture(t, selectDir, probePanic, code, fn)
		})
	}
}

func TestFixedInitialChannel(t *testing.T) {
	pkg := fixturePackage(selectDir)
	for _, name := range []string{"FullSetup", "BlockedSetup", "ClosedSetup", "ClosedTwiceSetup", "SendAfterSetup", "CloseAfterSetup"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "initial.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	m := fixturePackage(modelDir)
	t.Run("TestSelectCannotPark", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestSelectCannotPark"), ""), 8, 12, 5, 6)
	})
	for _, name := range []string{"TestSelectVariants", "TestNativeImplicitChoice"} {
		t.Run(name, func(t *testing.T) {
			fn := fixtureSetup(t, m(t).Func(name), "")
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst firstFailsSSA=%t\n", name == "TestNativeImplicitChoice")
			compareFixedFixture(t, modelDir, probeInitialPanic, code, fn)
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
	m := fixturePackage(modelDir)
	t.Run("TestChannels", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestChannels"), ""), 14, 20, 7, 12)
	})
	t.Run("TestBufferedHandoff", func(t *testing.T) {
		checkFixedGraph(t, modelDir, fixtureSetup(t, m(t).Func("TestBufferedHandoff"), "full"), 19, 30, 12, 25)
	})
}
