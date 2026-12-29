package schedtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// TestCompiledMatchedSchedules compares the two controls that currently
// have matched performance results. Build both machines in the example
// package so we can inspect private fields on each step.
func TestCompiledMatchedSchedules(t *testing.T) {
	runBaseline(t, "examples/race", "PageHits")
	runBaseline(t, "examples/indexed", "Latency")
}

func TestCompiledChannelOutcomes(t *testing.T) {
	for _, name := range []string{"JobResult", "QueuedResult", "Stream"} {
		runBaseline(t, "examples/selectcase", name)
	}
}

// Keep the old standalone frame API under test while the warehouse
// example compares the original handlers with compiled scenarios.
func TestCompiledCounterFrames(t *testing.T) {
	runSavedTests(t, "examples/counter", "counter_test.go", "counter_frames.txt")
}

func TestCompiledBarrier(t *testing.T) {
	const dir = "examples/barrier"
	checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("Batch"), 52, 108, 57, 630)
	runSavedTests(t, dir, "pool_sched_test.go", "barrier_checks.txt")
}

func TestCompiledSignal(t *testing.T) {
	const dir = "examples/signal"
	checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("Ready"), 12, 17, 6, 7)
	runSavedTests(t, dir, "signal_sched_test.go", "signal_checks.txt")
}

func TestCompiledLedger(t *testing.T) {
	const dir = "examples/ledger"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Payments"), 40, 68, 31, 80)
	checkFixedGraph(t, dir, pkg.Func("Declined"), 3, 3, 2, 2)
	runSavedTests(t, dir, "ledger_sched_test.go", "ledger_checks.txt")
}

func TestCompiledMailbox(t *testing.T) {
	const dir = "examples/mailbox"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Ready"), 9, 13, 5, 6)
	checkFixedGraph(t, dir, pkg.Func("Contended"), 115, 304, 190, 7092)
	checkFixedGraph(t, dir, pkg.Func("Timed"), 142, 308, 168, 3972)
	runSavedTests(t, dir, "mailbox_sched_test.go", "mailbox_checks.txt")
}

func runSavedTests(t *testing.T, dir, test, fixture string) {
	t.Helper()
	files := map[string]string{}
	addSavedTests(t, dir, test, fixture, files)
	bin := buildMachineTest(t, dir, []byte("package "+filepath.Base(dir)+"\n"), files)
	t.Log(runTestCommand(t, dir, bin, "-test.v"))
}

func addSavedTests(t *testing.T, dir, test, fixture string, files map[string]string) {
	t.Helper()
	addExamplePlan(t, dir, files)
	dest, err := filepath.Abs(filepath.Join(dir, test))
	if err != nil {
		t.Fatal(err)
	}
	frames, err := filepath.Abs(filepath.Join("internal/ssac/testdata/baseline", fixture))
	if err != nil {
		t.Fatal(err)
	}
	files[dest] = frames

}

func runBaseline(t *testing.T, dir, name string) {
	t.Run(name, func(t *testing.T) {
		code, err := compileFixedSetup(loadTestPackage(t, dir).Func(name))
		if err != nil {
			t.Fatal(err)
		}
		path, err := filepath.Abs(filepath.Join(dir, "baseline_ssa_test.go"))
		if err != nil {
			t.Fatal(err)
		}
		file, err := filepath.Abs("internal/ssac/testdata/baseline/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		over := map[string]string{path: file}
		addExamplePlan(t, dir, over)

		bin := buildMachineTest(t, dir, code, over)
		t.Log(runTestCommand(t, dir, bin, "-test.v", "-test.run=^TestBaseline$"))
	})
}

// Keep the frozen schedgen output out of the example and all ordinary
// builds. Only the historical comparisons need these constructors.
func addExamplePlan(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	dest, err := filepath.Abs(filepath.Join(dir, "plan_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	const revision = "b884ccc180e2ab88e51ef487de11647e9b0cd7c8"
	name := filepath.Base(dir) + "_plan.txt"
	cmd := exec.CommandContext(t.Context(), "git", "show", revision+":internal/ssac/testdata/baseline/"+name)
	data, err := cmd.Output()
	if err != nil {
		if exec.CommandContext(t.Context(), "git", "cat-file", "-e", revision).Run() != nil {
			t.Skip("historical comparison requires git revision " + revision)
		}
		t.Fatal(err)
	}
	// The frozen plans only use init to register constructors. Tests
	// call them directly, so omit the retired registration calls.
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, name, data, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i := len(file.Decls) - 1; i >= 0; i-- {
		fn, ok := file.Decls[i].(*ast.FuncDecl)
		if ok && fn.Name.Name == "init" && fn.Recv == nil {
			data = slices.Delete(data, fs.Position(fn.Pos()).Offset, fs.Position(fn.End()).Offset)
		}
	}
	src := filepath.Join(t.TempDir(), name)
	writeTestFile(t, src, data)
	files[dest] = src
}
