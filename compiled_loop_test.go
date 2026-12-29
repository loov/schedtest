package schedtest

import (
	_ "embed"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

//go:embed internal/compilertest/structcase/_checks/chosen_exit.go
var probeChosenExit []byte

//go:embed internal/modeltest/_checks/eventually.go
var probeEventually []byte

//go:embed internal/compilertest/loops/_checks/loop_budget.go
var probeLoopBudget []byte

//go:embed internal/compilertest/structcase/_checks/mixed_exit.go
var probeMixedExit []byte

//go:embed internal/modeltest/_checks/progress.go
var probeProgress []byte

//go:embed internal/modeltest/_checks/read_only.go
var probeReadOnly []byte

func TestFixedLoop(t *testing.T) {
	pkg := loadTestPackage(t, loopDir)
	for _, name := range []string{"word", "narrow", "wraps", "helper", "slice", "nested", "pointer"} {
		t.Run(name, func(t *testing.T) {
			// A slice read can add two shared accesses per iteration.
			fn := pkg.Func(name)
			checkCompiledGraph(t, loopDir, fn, fixedWithCrosscheck(t, fn, 8192, -1), 2, 2, 1, 1, 0)
		})
	}
	checkFaultArms(t, loopDir, pkg.Func("division"), 0, noLock)
	for _, name := range []string{"changing", "allocating", "growingText", "helperBudget"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "control_test.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
}

func TestFixedInline(t *testing.T) {
	pkg := fixturePackage(modelDir)
	for _, tc := range []struct {
		name                     string
		states, steps, runs, all int
	}{
		{"TestNarrowIntegers", 1, 1, 1, 1},
		{"TestLiveRegisters", 7, 8, 2, 2},
		{"TestPhiMoves", 9, 13, 5, 5},
		{"TestBranchResult", 11, 13, 3, 3},
		{"TestRegisterInputs", 4, 5, 2, 2},
		{"TestNonblockingSelect", 8, 12, 5, 6},
		{"TestBufferedHandoff", 12, 18, 7, 11},
		{"TestIndependentSlots", 26, 54, 29, 90},
		{"TestPlainActors", 26, 54, 29, 90},
		{"TestDependencies", 11, 17, 7, 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := map[string]string{"TestDependencies": "channel", "TestBufferedHandoff": "empty"}[tc.name]
			checkFixedGraph(t, modelDir, fixtureSetup(t, pkg(t).Func(tc.name), row), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	t.Run("TestInlineCheck", func(t *testing.T) {
		const dir = "examples/race"
		body := loadTestPackage(t, dir).Func("TestInlineCheck")
		checkFixedGraph(t, dir, fixtureSetup(t, body, ""), 6, 8, 3, 4)
	})
}

func TestFixedLoopBudget(t *testing.T) {
	pkg := fixturePackage(loopDir)
	for _, name := range []string{"spin", "limitEdge"} {
		t.Run(name, func(t *testing.T) {
			compareFixedFixture(t, loopDir, probeLoopBudget, fixedWithModel(t, pkg(t).Func(name)), pkg(t).Func(name))
		})
	}
	t.Run("captured", func(t *testing.T) {
		fn := pkg(t).Func("capturedBound")
		checkFixedGraph(t, loopDir, fn, 4, 4, 3, 3)
		checkSharedLoop(t, loopDir, fn, 16, 16, 3, 3)
	})
	for _, name := range []string{"unlimited", "descending", "overBudget", "skipIncrement", "skipTest", "wrapping"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func checkSharedLoop(t *testing.T, dir string, fn *ssa.Function, states, steps, runs, all int) {
	t.Helper()
	checkSharedGraphMerges(t, dir, fn, states, steps, runs, all, 0)
}

func checkSharedGraphMerges(t *testing.T, dir string, fn *ssa.Function, states, steps, runs, all, extra int) {
	t.Helper()
	src, err := compileSharedMachine(fn)
	if err != nil {
		t.Fatal(err)
	}
	src = fmt.Appendf(src, `
func modelSSA(cfg st.ModelConfig) (st.Machine[st.ModelState],error) {
	cfg.SharedMemory=true
	return cfg.Compile(%s)
}
`, fn.Name())
	checkCompiledGraph(t, dir, fn, src, states, steps, runs, all, extra)
}

func TestFixedProgress(t *testing.T) {
	pkg := fixturePackage(progressDir)
	for _, name := range []string{"Duplicate", "WriteArray"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg(t).Func(name)); err == nil || !strings.Contains(err.Error(), "program.go:") {
				t.Fatal(err)
			}
		})
	}
	tests := fixturePackage(modelDir)
	for _, tc := range []struct{ name, misuse string }{
		{"TestEventuallyReadOnly", "changed shared state"},
		{"TestEventuallyRejectsNotification", "condition operation in read-only check"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, err := compileFixedSetup(fixtureSetup(t, tests(t).Func(tc.name), ""))
			if err != nil {
				t.Fatal(err)
			}
			code = fmt.Appendf(code, "\nconst misuseSSA = %q\n", tc.misuse)
			checkFixedFixture(t, modelDir, probeReadOnly, code)
		})
	}
	for _, tc := range []struct {
		name    string
		stutter bool
	}{
		{"TestReplayNativeChecks", false},
		{"TestMutableGlobalRace", false},
		{"TestReplayNativeStutter", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := fixtureSetup(t, tests(t).Func(tc.name), "")
			code := fixedWithModel(t, fn)
			code = fmt.Appendf(code, "\nconst stutterSSA = %t\n", tc.stutter)
			compareFixedFixture(t, modelDir, probeProgress, code, fn)
		})
	}
	t.Run("Case", func(t *testing.T) {
		code, err := compileFixedSetup(fixtureSetup(t, tests(t).Func("TestEventually"), ""))
		if err != nil {
			t.Fatal(err)
		}
		checkFixedFixture(t, modelDir, probeEventually, code)
	})
}

func TestCompiledExitCases(t *testing.T) {
	pkg := fixturePackage(structDir)
	for _, tc := range []struct {
		setup, helper            string
		fixture                  []byte
		states, steps, runs, all int
	}{
		{"MixedExitDepths", "mixedExit", probeMixedExit, 38, 63, 29, 56},
		{"ChosenExit", "chooseExit", probeChosenExit, 24, 34, 16, 26},
	} {
		t.Run(tc.setup, func(t *testing.T) {
			fn := pkg(t).Func(tc.setup)
			checkFixedGraph(t, structDir, fn, tc.states, tc.steps, tc.runs, tc.all)
			code := frameCode(t, fn, pkg(t).Func(tc.helper))
			checkCompiledGraph(t, structDir, fn, code, tc.states, tc.steps, tc.runs, tc.all, 0)
			checkFixedFixture(t, structDir, tc.fixture, code)
		})
	}
}
