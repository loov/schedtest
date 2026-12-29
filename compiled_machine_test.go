package schedtest

import (
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

func loadTestPackage(t testing.TB, dir string) *ssa.Package {
	t.Helper()
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	files, err := meta.TestFiles(append(meta.GoFiles, meta.TestGoFiles...)[0])
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := loadPackage(meta, files)
	if err != nil {
		t.Fatal(err)
	}
	return pkg
}

func writeTestFile(t *testing.T, name string, b []byte) {
	t.Helper()
	if err := os.WriteFile(name, b, 0600); err != nil {
		t.Fatal(err)
	}
}

func buildMachineTest(t *testing.T, dir string, src []byte, extra map[string]string) string {
	t.Helper()
	tmp := t.TempDir()
	dest, err := filepath.Abs(filepath.Join(dir, "study_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatal("would shadow", dest)
	}
	path := filepath.Join(tmp, "study.go")
	writeTestFile(t, path, src)
	if extra == nil {
		extra = map[string]string{}
	}
	extra[dest] = path
	runtime, err := filepath.Abs("study_runtime.go")
	if err != nil {
		t.Fatal(err)
	}
	support, err := filepath.Abs("internal/ssac/testdata/fixed/runtime.txt")
	if err != nil {
		t.Fatal(err)
	}
	extra[runtime] = support
	overlay := filepath.Join(tmp, "overlay.json")
	b, err := json.Marshal(map[string]any{"Replace": extra})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, overlay, b)
	bin := filepath.Join(tmp, "study.test")
	cmd := exec.CommandContext(t.Context(), "go", "test", "-c", "-tags=schedtest_ssa", "-overlay="+overlay, "-o", bin, ".")
	cmd.Dir = dir
	if os.Getenv("SCHEDTEST_STUDY_COLD") != "" {
		// Isolate each child build. The host already loaded the SSA and
		// can otherwise warm much of the cache before timing starts.
		cmd.Env = append(cmd.Environ(), "GOCACHE="+filepath.Join(tmp, "cache"))
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s\n%s", err, out, src)
	}
	return bin
}

func runTestCommand(t *testing.T, dir, bin string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), bin, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return string(out)
}

// TestFixed compiles a fresh source fixture.
func TestFixed(t *testing.T) {
	const dir = "internal/ssac/testdata/fixed"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("PageHits")
	checkFixedGraph(t, dir, pkg.Func("Conditional"), 3, 4, 2, 2)
	checkFixedGraph(t, dir, pkg.Func("SelectCall"), 5, 7, 3, 3)
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compileFixedSetup(pkg.Func("Unsupported")); err == nil || !strings.Contains(err.Error(), "program.go:") {
		t.Fatalf("missing diagnostic: %v", err)
	}
	checkFixedFixture(t, dir, "check", code)
	checkFixedFixture(t, dir, "distinguished", fixedWithModel(t, pkg.Func("Distinguished")))
}

func TestFixedIndexed(t *testing.T) {
	const dir = "examples/indexed"
	fn := loadTestPackage(t, dir).Func("Latency")
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, "indexed", code)
}

func fixedWithModel(t *testing.T, fn *ssa.Function) []byte {
	t.Helper()
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	return appendModelFactory(fn, code)
}

func appendModelFactory(fn *ssa.Function, code []byte) []byte {
	if fn.Parent() == nil {
		code = fmt.Appendf(code, "\nfunc modelSSA(cfg st.ModelConfig)(st.Machine[st.ModelState],error){return cfg.Compile(%s)}\n", fn.Name())
	} else {
		pos := offsetOf(fn)
		code = fmt.Appendf(code, "\nfunc modelSSA(cfg st.ModelConfig)(st.Machine[st.ModelState],error){return st.CompileLiteral(cfg,%q,%d)}\n", pos.file, pos.offset)
	}
	return code
}

func checkFixedGraph(t *testing.T, dir string, fn *ssa.Function, states, steps, runs, all int) {
	t.Helper()
	checkFixedGraphMerges(t, dir, fn, states, steps, runs, all, 0)
}

// Some continuations no longer need a caller operand retained by the
// model. Still check every prefix leading into and out of each merge.
func checkFixedGraphMerges(t *testing.T, dir string, fn *ssa.Function, states, steps, runs, all, extra int) {
	t.Helper()
	checkCompiledGraph(t, dir, fn, fixedWithModel(t, fn), states, steps, runs, all, extra)
}

func checkCompiledGraph(t *testing.T, dir string, fn *ssa.Function, code []byte, states, steps, runs, all, extra int) {
	t.Helper()
	code = append(code, "\nvar graphMachineSSA=machineSSA\n"...)
	checkBoundGraph(t, dir, fn, code, states, steps, runs, all, extra)
}

func checkBoundGraph(t *testing.T, dir string, fn *ssa.Function, code []byte, states, steps, runs, all, extra int) {
	t.Helper()
	code = fmt.Appendf(code, "const statesSSA,stepsSSA,runsSSA,allSSA,extraSSA=%d,%d,%d,%d,%d\n", states, steps, runs, all, extra)
	body, err := os.ReadFile("internal/ssac/testdata/fixed/graph.txt")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "graph.go")
	writeTestFile(t, path, append([]byte("package "+fn.Pkg.Pkg.Name()+"\n"), body...))
	// A group offers one name in the model. Its native replay
	// label includes the member index, as does the fixed machine.
	runFixedFixture(t, dir, path, code, true, fn)
}

func compareFixedFixture(t *testing.T, dir, fixture string, code []byte, roots ...*ssa.Function) {
	t.Helper()
	runFixedFixture(t, dir, "internal/ssac/testdata/fixed/"+fixture+".txt", code, true, roots...)
}

func checkFixedFixture(t *testing.T, dir, fixture string, code []byte) {
	t.Helper()
	runFixedFixture(t, dir, "internal/ssac/testdata/fixed/"+fixture+".txt", code, false)
}

// Compare fixed searches against independently stored managed frames.
func runFixedFixture(t *testing.T, dir, path string, code []byte, compare bool, roots ...*ssa.Function) {
	t.Helper()
	tests, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	dest, err := filepath.Abs(dir + "/check_ssa_test.go")
	if err != nil {
		t.Fatal(err)
	}
	over := map[string]string{dest: tests}
	if compare {
		addManagedReference(t, dir, over, roots...)
	}

	bin := buildMachineTest(t, dir, code, over)
	runTestCommand(t, dir, bin, "-test.run=^TestCompiled$")
	if compare {
		runTestCommand(t, dir, bin, "-test.run=^TestCompare$")
	}
}

func TestFixedSlice(t *testing.T) {
	const dir = "internal/ssac/testdata/slices"
	// go test ./... skips testdata. Run the reference searches before
	// installing the guards that disable the existing runners.
	t.Run("Model", func(t *testing.T) {
		runTestCommand(t, dir, "go", "test", "-count=1", ".")
	})
	pkg := loadTestPackage(t, dir)
	for _, tc := range []struct{ name, fixture string }{
		{"Grow", "slices"}, {"Overlap", "overlap"}, {"Direct", "direct"},
		{"Offset", "offset"}, {"Capture", "capture"}, {"Observe", "observe"},
		{"Identity", "identity"}, {"Rebind", "rebind"},
		{"Reassign", "reassign"}, {"Publish", "publish"}, {"Replace", "replace"},
		{"Boundary", "boundary"}, {"Chain", "chain"},
		{"Links", "links"}, {"Relay", "relay"}, {"Deep", "deep"},
		{"Setup", "setup"}, {"Bulk", "bulk"},
		{"Recursive", "recursive"}, {"Diamond", "diamond"}, {"Mutual", "mutual"},
		{"Push", "push"}, {"Drop", "drop"},
		{"Exchange", "exchange"}, {"Roles", "roles"}, {"Wide", "wide"},
		{"Pop", "pop"}, {"Branches", "branches"}, {"Fork", "fork"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			src, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkFixedFixture(t, dir, tc.fixture, src)
		})
	}
	for _, name := range []string{"Unbounded", "TooLarge", "Reinitialize", "ClearView", "BadSecond", "MapField", "EscapeField", "SaveField", "DynamicLinks"} {
		fn := pkg.Func(name)
		file := filepath.Base(fn.Prog.Fset.Position(fn.Pos()).Filename)
		if _, err := compileFixedSetup(fn); err == nil || !strings.Contains(err.Error(), file+":") {
			t.Errorf("%s: expected source diagnostic, got %v", name, err)
		}
	}
}

func TestFixedRestore(t *testing.T) {
	const dir = "examples/race"
	fn := loadTestPackage(t, dir).Func("Restore")
	src, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, "restore", src)
}

func TestFixedInitial(t *testing.T) {
	const dir = "internal/ssac/testdata/slices"
	pkg := loadTestPackage(t, dir)
	if _, err := compileFixedSetup(pkg.Func("ReassignArray")); err == nil || !strings.Contains(err.Error(), "initial.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
	checkFixedGraph(t, dir, pkg.Func("Initial"), 5, 7, 3, 3)
}

// addManagedReference emits only managed code so a fixed machine cannot end up
// comparing its own state graph with another instance of itself.
func addManagedReference(t *testing.T, dir string, files map[string]string, roots ...*ssa.Function) {
	t.Helper()
	var pkg *ssa.Package
	if len(roots) > 0 {
		pkg = roots[0].Pkg
	} else {
		pkg = loadTestPackage(t, dir)
		roots = setupRoots(pkg)
	}
	shapes := frameShapes{}
	index := setupIndex{}
	for _, fn := range roots {
		addr := setupPosition(pkg.Pkg.Path(), fn)
		for _, shared := range []bool{false, true} {
			layout, err := (setupRequest{host: fn, shared: shared}).layout(shapes)
			if err != nil {
				continue
			}
			index.add(addr, selection{literal: fn.Parent() != nil, shared: shared}, layout.managedExpr())
		}
	}
	dest, err := filepath.Abs(filepath.Join(dir, "reference_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	code := referenceSource(pkg.Pkg.Name(), shapes, index)
	path := filepath.Join(t.TempDir(), "reference.go")
	writeTestFile(t, path, code)
	files[dest] = path
}

func compileFixedSetup(fn *ssa.Function) ([]byte, error) {
	return compileFixedMachine(fn, nil)
}

func compileFixedMachine(fn, frame *ssa.Function) (src []byte, err error) {
	defer recoverFixed(fn, &err)
	if uninstantiated(fn) || len(fn.FreeVars) != 0 {
		return nil, fmt.Errorf("%s: need a closed non-generic scenario", fn)
	}
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		return nil, err
	}
	return emitFixedCalls(fn, &a, frame)
}

func compileSharedMachine(fn *ssa.Function) (src []byte, err error) {
	defer recoverFixed(fn, &err)
	a, err := analyze(fn, ModelConfig{SharedMemory: true})
	if err != nil {
		return nil, err
	}
	return emitFixed(fn, &a)
}

// Standalone fixtures refer to unprefixed private declarations. Format
// only these test inputs, where assertions compare Go source snippets.
func emitFixed(fn *ssa.Function, a *analysis) ([]byte, error) {
	return emitFixedCalls(fn, a, nil)
}

func emitFixedCalls(fn *ssa.Function, a *analysis, frame *ssa.Function) ([]byte, error) {
	src, err := emitFixedTemplate(fn, a, frame)
	if err != nil {
		return nil, err
	}
	return format.Source(src.Bind(""))
}

func referenceSource(pkg string, shapes frameShapes, index setupIndex) []byte {
	return append(shapes.source(pkg), index.source()...).Bind("")
}
