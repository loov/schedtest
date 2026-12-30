package schedtest

import (
	"errors"
	"fmt"
	"go/format"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// An empty file or zero line leaves that part of the position unconstrained.
func diagnosticAt(err error, file string, line int) bool {
	d, ok := errors.AsType[*compiler.Diagnostic](err)
	if !ok || !d.Pos.IsValid() || d.Pos.Filename == "" {
		return false
	}
	return (file == "" || filepath.Base(d.Pos.Filename) == file) && (line == 0 || d.Pos.Line == line)
}

func TestDiagnosticAt(t *testing.T) {
	msg := errors.New("other.go:5: referenced from setup.go:8")
	err := errors.Join(errors.New("analysis"), &compiler.Diagnostic{
		Pos: token.Position{Filename: "pkg/other.go", Line: 5}, Err: msg,
	})
	if !diagnosticAt(err, "other.go", 5) || diagnosticAt(err, "other.go", 8) ||
		diagnosticAt(err, "setup.go", 8) || diagnosticAt(msg, "other.go", 5) {
		t.Fatal("expected only the structured position to match")
	}
}

func TestAnalysisIssueColumns(t *testing.T) {
	left := &compiler.Diagnostic{Pos: token.Position{Filename: "pair.go", Line: 4, Column: 2}, Err: errors.New("pair.go:4: unsupported global")}
	right := &compiler.Diagnostic{Pos: token.Position{Filename: "pair.go", Line: 4, Column: 9}, Err: left.Err}
	issues := analysisIssues{left, right}
	if got := issues.Error(); got != "pair.go:4: unsupported global" {
		t.Fatal(got)
	}
	if !errors.Is(issues, left) || !errors.Is(issues, right) {
		t.Fatal("lost a source position")
	}
}

func loadTestPackage(t testing.TB, dir string) *ssa.Package {
	t.Helper()
	_, pkg := testPackageSource(t, dir)
	return pkg
}

func testPackageSource(t testing.TB, dir string) (gosource.Package, *ssa.Package) {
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
	return meta, pkg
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

// Keep the original emitter available as a reference for layout tests,
// coverage comparisons and benchmarks.
func emitFixedTemplate(fn *ssa.Function, a *analysis) (compiler.Source, error) {
	return emitFixedFrame(fn, a, nil)
}

func emitFixedFrame(fn *ssa.Function, a *analysis, frame *ssa.Function) (src compiler.Source, err error) {
	defer recoverFixed(fn, &err)
	cfg, err := fixedConfig(fn, a)
	if err != nil {
		return nil, err
	}
	cfg.Frame = frame
	return compiler.Fixed(fn, cfg)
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
	return emitFixedFrame(fn, &a, frame)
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
	src, err := emitFixedFrame(fn, a, frame)
	if err != nil {
		return nil, err
	}
	return format.Source(src.Bind(""))
}

func referenceSource(pkg string, shapes frameShapes, index setupIndex) []byte {
	return append(shapes.source(pkg), index.source()...).Bind("")
}
