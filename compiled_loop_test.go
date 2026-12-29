package schedtest

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestFixedLoop(t *testing.T) {
	const dir = "internal/ssac/testdata/loops"
	pkg := loadTestPackage(t, dir)
	t.Run("SharedMemory", func(t *testing.T) {
		runGoTests(t, dir, "TestUpdatesShared")
	})
	for _, name := range []string{"word", "narrow", "wraps", "helper", "slice", "nested", "pointer"} {
		t.Run(name, func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func(name), 2, 2, 1, 1) })
	}
	t.Run("arithmetic", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("arithmetic"), 3, 3, 1, 1) })
	t.Run("branch", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("branch"), 11, 13, 3, 3) })
	t.Run("writeHelper", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("writeHelper"), 1, 1, 1, 1) })
	t.Run("capturedHelper", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("capturedHelper"), 2, 3, 2, 2) })
	t.Run("updates", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("updates"), 71, 118, 52, 140) })
	checkFaultArms(t, dir, pkg.Func("division"), 0, "false")
	for _, name := range []string{"changing", "allocating", "growingText", "helperBudget"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err == nil || !strings.Contains(err.Error(), "control_test.go:") {
				t.Fatalf("missing source diagnostic: %v", err)
			}
		})
	}
	const slices = "internal/ssac/testdata/slices"
	t.Run("BackEdge", func(t *testing.T) {
		checkFixedGraph(t, slices, loadTestPackage(t, slices).Func("BackEdge"), 3, 3, 1, 1)
	})
}

func TestFixedInline(t *testing.T) {
	const dir = "internal/modeltest"
	pkg := loadTestPackage(t, dir)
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
			checkFixedGraph(t, dir, fixtureSetup(t, pkg.Func(tc.name), row), tc.states, tc.steps, tc.runs, tc.all)
		})
	}
	t.Run("TestInlineCheck", func(t *testing.T) {
		const dir = "examples/race"
		body := loadTestPackage(t, dir).Func("TestInlineCheck")
		checkFixedGraph(t, dir, fixtureSetup(t, body, ""), 6, 8, 3, 4)
	})
}

func TestFixedLoopBudget(t *testing.T) {
	const dir = "internal/ssac/testdata/loops"
	pkg := loadTestPackage(t, dir)
	for _, name := range []string{"spin", "limitEdge"} {
		t.Run(name, func(t *testing.T) {
			compareFixedFixture(t, dir, "_checks/loop_budget.go", fixedWithModel(t, pkg.Func(name)), pkg.Func(name))
		})
	}
	t.Run("reset", func(t *testing.T) { checkFixedGraph(t, dir, pkg.Func("reset"), 6, 7, 2, 2) })
	t.Run("captured", func(t *testing.T) {
		fn := pkg.Func("capturedBound")
		checkFixedGraph(t, dir, fn, 4, 4, 3, 3)
		checkSharedLoop(t, dir, fn, 16, 16, 3, 3)
	})
	for _, name := range []string{"unlimited", "descending", "overBudget", "skipIncrement", "skipTest", "wrapping"} {
		t.Run(name, func(t *testing.T) {
			if _, err := compileFixedSetup(pkg.Func(name)); err != nil {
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
