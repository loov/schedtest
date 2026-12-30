package schedtest

import (
	_ "embed"
	"fmt"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

//go:embed examples/indexed/_checks/indexed.go
var probeIndexed []byte

//go:embed examples/race/_checks/restore.go
var probeRestore []byte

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
	if extra == nil {
		extra = map[string]string{}
	}
	addFixtureSource(t, dir, extra, "machine", src)
	build := gosource.Build{Context: t.Context()}
	if os.Getenv("SCHEDTEST_STUDY_COLD") != "" {
		// Isolate each child build. Loading the SSA can otherwise warm
		// much of the cache before timing starts.
		build.CacheDir = filepath.Join(tmp, "cache")
	}
	bin, err := buildOverlayTest(t, build, dir, tmp, extra)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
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

func TestFixedIndexed(t *testing.T) {
	const dir = "examples/indexed"
	fn := loadTestPackage(t, dir).Func("Latency")
	code, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, probeIndexed, code)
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
	return append(code, modelFactory(fn).Bind("")...)
}

func modelFactory(fn *ssa.Function) compiler.Source {
	var src compiler.Source
	src.Line("\nfunc @modelSSA(cfg @st.ModelConfig)(@st.Machine[@st.ModelState],error){")
	if fn.Parent() == nil {
		src.Line("return cfg.Compile(%s)", fn.Name())
	} else {
		pos := offsetOf(fn)
		src.Line("return @st.CompileLiteral(cfg,%q,%d)", pos.file, pos.offset)
	}
	src.Line("}")
	return src
}

func checkFixedGraph(t *testing.T, dir string, fn *ssa.Function, states, steps, runs, all int) {
	t.Helper()
	checkCompiledGraph(t, dir, fn, fixedWithModel(t, fn), states, steps, runs, all, 0)
}

func checkCompiledGraph(t *testing.T, dir string, fn *ssa.Function, code []byte, states, steps, runs, all, extra int) {
	t.Helper()
	runMachineChecks(t, dir, fn, code, machineChecks{graph: graphCheck(states, steps, runs, all, extra)})
}

func compareFixedFixture(t *testing.T, dir string, fixture, code []byte, fn *ssa.Function) {
	t.Helper()
	if fn == nil {
		t.Fatalf("%s: missing managed setup", dir)
	}
	runFixedFixture(t, dir, fixture, code, fn)
}

func checkFixedFixture(t *testing.T, dir string, fixture, code []byte) {
	t.Helper()
	runFixedFixture(t, dir, fixture, code, nil)
}

// Compare fixed searches against independently stored managed frames.
func runFixedFixture(t *testing.T, dir string, probe, code []byte, ref *ssa.Function) {
	t.Helper()
	over := map[string]string{}
	addFixtureSource(t, dir, over, "check", probe)
	d := fixtureDriver{}
	d.add("compiled", "checkCompiled")
	if ref != nil {
		d.add("compare", "checkCompare")
	}
	d.run(t, dir, code, over, ref)
}

func TestFixedRestore(t *testing.T) {
	const dir = "examples/race"
	fn := loadTestPackage(t, dir).Func("Restore")
	src, err := compileFixedSetup(fn)
	if err != nil {
		t.Fatal(err)
	}
	checkFixedFixture(t, dir, probeRestore, src)
}

func addManagedReference(t *testing.T, dir string, files map[string]string, roots ...*ssa.Function) {
	t.Helper()
	addFixtureSource(t, dir, files, "reference", managedReference(t, roots...))
}

// Emit only managed code so a fixed machine cannot end up comparing
// its own state graph with another instance of itself.
func managedReference(t *testing.T, roots ...*ssa.Function) []byte {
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
	return referenceSource(pkg.Pkg.Name(), c.blocks, c.index)
}

func compileFixedSetup(fn *ssa.Function) ([]byte, error) {
	return compileFixedMachine(fn, nil)
}

func compileFixedMachine(fn, frame *ssa.Function) ([]byte, error) {
	src, err := fixtureTemplate(fn, frame)
	if err != nil {
		return nil, err
	}
	return format.Source(src.Bind(""))
}

func fixtureTemplate(fn, frame *ssa.Function) (src compiler.Source, err error) {
	defer recoverFixed(fn, &err)
	if uninstantiated(fn) || len(fn.FreeVars) != 0 {
		return nil, fmt.Errorf("%s: need a closed non-generic scenario", fn)
	}
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		return nil, err
	}
	return emitFixedTemplate(fn, &a, frame)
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
