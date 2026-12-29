package schedtest

import (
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
	const cases = "internal/ssac/testdata/selectcase"
	for _, dir := range []string{examples, cases} {
		pkg := loadTestPackage(t, dir)
		for _, tc := range []struct {
			path, name               string
			states, steps, runs, all int
		}{
			{examples, "Stream", 22, 34, 13, 122},
			{examples, "JobResult", 18, 32, 16, 39},
			{examples, "QueuedResult", 20, 33, 16, 39},
			{cases, "Signals", 18, 28, 11, 32},
			{cases, "Relay", 23, 44, 22, 152},
			{cases, "Pair", 9, 12, 5, 8},
			{cases, "Poll", 22, 35, 16, 28},
			{cases, "Closed", 4, 5, 2, 2},
			{cases, "Drain", 20, 32, 13, 39},
			{cases, "Deliver", 9, 12, 4, 6},
		} {
			if tc.path != dir {
				continue
			}
			t.Run(tc.name, func(t *testing.T) {
				checkFixedGraph(t, dir, pkg.Func(tc.name), tc.states, tc.steps, tc.runs, tc.all)
			})
		}
	}
}

func TestFixedChannelLimits(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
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
	checkFixedFixture(t, dir, "_checks/stuck.go", code)
}

func TestFixedChannelReplay(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	fn := loadTestPackage(t, dir).Func("Snapshot")
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	compareFixedFixture(t, dir, "_checks/channel_replay.go", code, fn)
}

func TestFixedPanic(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("RecoverPanic"), 1, 1, 1, 1)
	checkFixedGraph(t, dir, pkg.Func("HelperRecover"), 2, 2, 1, 1)
	checkFaultArms(t, dir, pkg.Func("DivideDefer"), 0, "s.W0")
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
			compareFixedFixture(t, dir, "_checks/panic.go", code, fn)
		})
	}
}

func TestFixedChannelAliases(t *testing.T) {
	const dir = "internal/ssac/testdata/selectcase"
	pkg := loadTestPackage(t, dir)
	t.Run("Alias", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("Alias"), 6, 8, 3, 4)
		checkSharedLoop(t, dir, pkg.Func("Alias"), 11, 16, 6, 12)
	})
	t.Run("Directional", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("Directional"), 63, 160, 98, 1750)
		checkSharedLoop(t, dir, pkg.Func("Directional"), 195, 560, 366, 0)
	})
	t.Run("LateChannel", func(t *testing.T) {
		checkFixedGraph(t, dir, pkg.Func("LateChannel"), 2, 2, 1, 1)
		checkSharedLoop(t, dir, pkg.Func("LateChannel"), 3, 3, 1, 1)
	})
}
