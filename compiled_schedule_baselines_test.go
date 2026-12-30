package schedtest

import (
	"bytes"
	_ "embed"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

//go:embed examples/rowbuffer/_checks/row_buffer.go
var probeRowBuffer []byte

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
	runSavedTests(t, "examples/counter", "counter_test.go", "counter_frames.txt", "TestGeneratedCaller", "TestResume", "TestBothSearches", "TestNativeEquivalence", "TestCanceledRecount")
}

func TestCompiledBarrier(t *testing.T) {
	const dir = "examples/barrier"
	checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("Batch"), 52, 108, 57, 630)
	runSavedTests(t, dir, "pool_sched_test.go", "barrier_checks.txt", "TestBatch", "TestPool")
}

func TestCompiledSignal(t *testing.T) {
	const dir = "examples/signal"
	checkFixedGraph(t, dir, loadTestPackage(t, dir).Func("Ready"), 12, 17, 6, 7)
	runSavedTests(t, dir, "signal_sched_test.go", "signal_checks.txt", "TestReady", "TestNativeSignal")
}

func TestCompiledLedger(t *testing.T) {
	const dir = "examples/ledger"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Payments"), 40, 68, 31, 80)
	checkFixedGraph(t, dir, pkg.Func("Declined"), 3, 3, 2, 2)
	runSavedTests(t, dir, "ledger_sched_test.go", "ledger_checks.txt", "TestLedger")
}

func TestCompiledMailbox(t *testing.T) {
	const dir = "examples/mailbox"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Ready"), 9, 13, 5, 6)
	checkFixedGraph(t, dir, pkg.Func("Contended"), 115, 304, 190, 7092)
	checkFixedGraph(t, dir, pkg.Func("Timed"), 142, 308, 168, 3972)
	runSavedTests(t, dir, "mailbox_sched_test.go", "mailbox_checks.txt", "TestBothOrders", "TestNativeResult", "TestNativeWaitPrefix", "TestCopies", "TestWaiterSymmetry", "TestReversibleWaits")
}

func runSavedTests(t *testing.T, dir, test, fixture string, names ...string) {
	t.Helper()
	files := map[string]string{}
	addSavedTests(t, dir, test, fixture, files)
	// The saved tests replace the example's tests of the same name.
	// Only the generated plan adds a new file to the package.
	setTestOverlay(t, files)
	plan := map[string]string{}
	addExamplePlan(t, dir, plan)
	bin, err := buildOverlayTest(t, gosource.Build{Context: t.Context()}, dir, t.TempDir(), plan)
	if err != nil {
		t.Fatal(err)
	}
	runSuite(t, dir, bin, names...)
}

func addSavedTests(t *testing.T, dir, test, fixture string, files map[string]string) {
	t.Helper()
	dest, err := filepath.Abs(filepath.Join(dir, test))
	if err != nil {
		t.Fatal(err)
	}
	frames, err := filepath.Abs(filepath.Join("internal/compiler/testdata/baseline", fixture))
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
		file, err := filepath.Abs("internal/compiler/testdata/baseline/" + name + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		over := map[string]string{path: file}
		addExamplePlan(t, dir, over)

		bin := buildMachineTest(t, dir, code, over)
		t.Log(requireTest(t, dir, bin, "TestBaseline"))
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
	src := filepath.Join(t.TempDir(), name)
	writeTestFile(t, src, adaptHistoricalPlan(t, name, data))
	files[dest] = src
}

// The pinned generators use the old scheduler parameter type. Adapt
// only that type in the temporary copy. Actor methods named Run still
// execute the original generated code.
func adaptHistoricalPlan(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, name, data, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The frozen plans only use init to register constructors. Tests
	// call them directly, so omit the retired registration calls.
	file.Decls = slices.DeleteFunc(file.Decls, func(d ast.Decl) bool {
		fn, ok := d.(*ast.FuncDecl)
		return ok && fn.Name.Name == "init" && fn.Recv == nil
	})
	ast.Inspect(file, func(n ast.Node) bool {
		field, ok := n.(*ast.Field)
		if !ok {
			return true
		}
		ptr, ok := field.Type.(*ast.StarExpr)
		if !ok {
			return true
		}
		sel, ok := ptr.X.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Obj == nil && pkg.Name == "schedtest" && sel.Sel.Name == "Run" {
			sel.Sel.Name = "Scheduler"
		}
		return true
	})
	var out bytes.Buffer
	if err := format.Node(&out, fs, file); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// The generated transfer state and the original setup are private
// to the example. Compare them in an ordinary test overlay there.
func TestCompiledRowBufferSchedules(t *testing.T) {
	const dir = "examples/rowbuffer"
	src := probeRowBuffer
	files := map[string]string{}
	addSavedTests(t, dir, "buffer_sched_test.go", "rowbuffer_checks.txt", files)
	addExamplePlan(t, dir, files)
	dest, err := filepath.Abs(filepath.Join(dir, "study_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "check.go")
	writeTestFile(t, path, src)
	files[dest] = path
	setTestOverlay(t, files)
	checkOverlaySuite(t, dir, "TestTransferGraph", "TestTransfer", "TestInterruptible", "TestDeadlineRace")
}

func TestCompiledRowBuffer(t *testing.T) {
	const dir = "examples/rowbuffer"
	pkg := loadTestPackage(t, dir)
	checkFixedGraph(t, dir, pkg.Func("Transfer"), 1387, 4332, 2946, 0)
	checkFixedGraph(t, dir, pkg.Func("Interruptible"), 49584, 180748, 131209, 0)
}
