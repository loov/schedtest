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
	return buildMachineIn(t, t.TempDir(), dir, src, extra)
}

func buildMachineIn(t *testing.T, tmp, dir string, src []byte, extra map[string]string) string {
	t.Helper()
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
	for _, name := range []string{"runtime", "crosscheck"} {
		dest, err := filepath.Abs("study_" + name + ".go")
		if err != nil {
			t.Fatal(err)
		}
		support, err := filepath.Abs(filepath.Join("internal/fixturetest/_overlay", name+".go"))
		if err != nil {
			t.Fatal(err)
		}
		extra[dest] = support
	}
	overlay := filepath.Join(tmp, "overlay.json")
	b, err := json.Marshal(map[string]any{"Replace": extra})
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, overlay, b)
	bin := filepath.Join(tmp, "study.test")
	build := gosource.Build{}
	env, err := build.GOFLAGS()
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"test", "-c"}, build.TestFlags(env, boundaryTag)...)
	args = append(args, "-overlay="+overlay, "-o", bin, ".")
	cmd := exec.CommandContext(t.Context(), "go", args...)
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
	pkg := loadTestPackage(t, fixedDir)
	fn := pkg.Func("PageHits")
	checkFixedGraph(t, fixedDir, pkg.Func("Conditional"), 3, 4, 2, 2)
	checkFixedGraph(t, fixedDir, pkg.Func("SelectCall"), 5, 7, 3, 3)
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compileFixedSetup(pkg.Func("Unsupported")); err == nil || !strings.Contains(err.Error(), "program.go:") {
		t.Fatalf("missing diagnostic: %v", err)
	}
	checkFixedFixture(t, fixedDir, "_checks/page_hits.go", code)
	checkFixedFixture(t, fixedDir, "_checks/distinguished.go", fixedWithModel(t, pkg.Func("Distinguished")))
}

func TestFixedIndexed(t *testing.T) {
	const dir = "examples/indexed"
	fn := loadTestPackage(t, dir).Func("Latency")
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, "_checks/indexed.go", code)
}

func fixedWithModel(t *testing.T, fn *ssa.Function) []byte {
	t.Helper()
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	return appendModelFactory(fn, code)
}

// Keep the usual comparison for every mode, including negative
// symmetry tests and shared-memory paths with many individual stores.
func fixedWithCrosscheck(t *testing.T, fn *ssa.Function, steps, swap int) []byte {
	t.Helper()
	if crossCheck() == nil || steps == 0 && swap < 0 {
		return fixedWithModel(t, fn)
	}
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Appendf(code, "\nfunc modelSSA(cfg st.ModelConfig)(st.Machine[st.ModelState],error){return st.CompileFixture(cfg,%s,%d,%d)}\n", fn.Name(), steps, swap)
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
	params := fmt.Sprintf("States:%d,Steps:%d,Runs:%d,All:%d,Extra:%d, CallbackSlots:st.CallbackSlots, EntryLabel:st.EntryLabel", states, steps, runs, all, extra)
	runMachineChecks(t, dir, fn, code, "Graph", "graphMachineSSA", params, true)
}

func compareFixedFixture(t *testing.T, dir, fixture string, code []byte, fn *ssa.Function) {
	t.Helper()
	if fn == nil {
		t.Fatalf("%s %s: missing managed setup", dir, fixture)
	}
	runFixedFixture(t, dir, filepath.Join(dir, fixture), code, fn)
}

func checkFixedFixture(t *testing.T, dir, fixture string, code []byte) {
	t.Helper()
	runFixedFixture(t, dir, filepath.Join(dir, fixture), code, nil)
}

// Compare fixed searches against independently stored managed frames.
func runFixedFixture(t *testing.T, dir, path string, code []byte, ref *ssa.Function) {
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
	if ref != nil {
		addManagedReference(t, dir, over, ref)
	}

	checks := `"compiled":checkCompiled,`
	if ref != nil {
		checks += `"compare":checkCompare,`
	}
	bin := buildFixture(t, t.TempDir(), dir, code, over, checks)
	requireFixture(t, dir, bin, path, "compiled")
	if ref != nil {
		requireFixture(t, dir, bin, path, "compare")
	}
}

func TestFixedSlice(t *testing.T) {
	// go test ./... skips testdata. Run the reference searches before
	// installing the guards that disable the existing runners.
	t.Run("Model", func(t *testing.T) {
		runGoTests(t, sliceDir, "TestEdges", "TestGraphs", "TestGroups", "TestGroupsShared", "TestGrow", "TestCapture", "TestShared", "TestIdentity", "TestRebind", "TestPublish")
	})
	pkg := loadTestPackage(t, sliceDir)
	for _, tc := range []struct{ name, fixture string }{
		{"Grow", "_checks/slices.go"}, {"Overlap", "_checks/overlap.go"}, {"Direct", "_checks/direct.go"},
		{"Offset", "_checks/offset.go"}, {"Capture", "_checks/capture.go"}, {"Observe", "_checks/observe.go"},
		{"Identity", "_checks/identity.go"}, {"Rebind", "_checks/rebind.go"},
		{"Reassign", "_checks/reassign.go"}, {"Publish", "_checks/publish.go"}, {"Replace", "_checks/replace.go"},
		{"Boundary", "_checks/boundary.go"}, {"Chain", "_checks/chain.go"},
		{"Links", "_checks/links.go"}, {"Relay", "_checks/relay.go"}, {"Deep", "_checks/deep.go"},
		{"Setup", "_checks/setup.go"}, {"Bulk", "_checks/bulk.go"},
		{"Recursive", "_checks/recursive.go"}, {"Diamond", "_checks/diamond.go"}, {"Mutual", "_checks/mutual.go"},
		{"Push", "_checks/push.go"}, {"Drop", "_checks/drop.go"},
		{"Exchange", "_checks/exchange.go"}, {"Roles", "_checks/roles.go"}, {"Wide", "_checks/wide.go"},
		{"Pop", "_checks/pop.go"}, {"Branches", "_checks/branches.go"}, {"Fork", "_checks/fork.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fn := pkg.Func(tc.name)
			src, err := compileFixedSetup(fn)
			if err != nil {
				t.Fatal(err)
			}
			checkFixedFixture(t, sliceDir, tc.fixture, src)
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
	checkFixedFixture(t, dir, "_checks/restore.go", src)
}

func TestFixedInitial(t *testing.T) {
	pkg := loadTestPackage(t, sliceDir)
	if _, err := compileFixedSetup(pkg.Func("ReassignArray")); err == nil || !strings.Contains(err.Error(), "initial.go:") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
	checkFixedGraph(t, sliceDir, pkg.Func("Initial"), 5, 7, 3, 3)
}

// addManagedReference emits only managed code so a fixed machine cannot end up
// comparing its own state graph with another instance of itself.
func addManagedReference(t *testing.T, dir string, files map[string]string, roots ...*ssa.Function) {
	t.Helper()
	if len(roots) == 0 {
		t.Fatal("missing managed setup")
	}
	pkg := roots[0].Pkg
	link := testLinker{blocks: make(frameShapes)}
	c := link.compiler(pkg)
	for _, fn := range roots {
		for _, shared := range []bool{false, true} {
			if err := c.add(pkg.Pkg.Path(), setupRequest{host: fn, shared: shared}); err != nil {
				t.Fatal(err)
			}
		}
	}
	dest, err := filepath.Abs(filepath.Join(dir, "reference_ssa_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	code := referenceSource(pkg.Pkg.Name(), c.blocks, c.index)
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
