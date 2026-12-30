package schedtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"go/scanner"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/ssa"
)

// An empty file or zero line leaves that part of the position unconstrained.
func diagnosticAt(err error, file string, line int) bool {
	var pos token.Position
	if d, ok := errors.AsType[*compiler.Diagnostic](err); ok {
		pos = d.Pos
	} else if d, ok := errors.AsType[*scanner.Error](err); ok {
		pos = d.Pos
	}
	return pos.IsValid() && pos.Filename != "" && (file == "" || filepath.Base(pos.Filename) == file) && (line == 0 || pos.Line == line)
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

func snapshotWithReference(t *testing.T, fn *ssa.Function) []byte {
	t.Helper()
	code, err := compileSnapshot(fn)
	if err != nil {
		t.Fatal(err)
	}
	return appendModelFactory(fn, code)
}

func appendModelFactory(fn *ssa.Function, code []byte) []byte {
	return append(code, modelFactory(fn, false, machineChecks{}).Bind("")...)
}

func modelFactory(fn *ssa.Function, shared bool, checks machineChecks) compiler.Source {
	var src compiler.Source
	src.Line("\nfunc @modelSSA(cfg @st.ModelConfig)(@st.Machine[@st.ModelState],error){")
	if shared {
		src.Line("cfg.SharedMemory=true")
	}
	if fn.Parent() == nil {
		steps, swap := 0, -1
		if checks.graph != nil {
			steps = checks.graph.CrosscheckSteps
		}
		if checks.lanes != nil {
			swap = checks.lanes.RejectedSwap
		}
		src.Line("return @st.CompileFixture(cfg,%s,%d,%d)", fn.Name(), steps, swap)
	} else {
		pos := offsetOf(fn)
		src.Line("return @st.CompileLiteral(cfg,%q,%d)", pos.file, pos.offset)
	}
	src.Line("}")
	return src
}

func checkSnapshotGraph(t *testing.T, dir string, fn *ssa.Function, states, steps, runs, all int) {
	t.Helper()
	checkCompiledGraph(t, dir, fn, snapshotWithReference(t, fn), states, steps, runs, all, 0)
}

func checkCompiledGraph(t *testing.T, dir string, fn *ssa.Function, code []byte, states, steps, runs, all, extra int) {
	t.Helper()
	runMachineChecks(t, dir, fn, code, machineChecks{graph: graphCheck(states, steps, runs, all, extra)})
}

func compareSnapshotFixture(t *testing.T, dir string, fixture, code []byte, fn *ssa.Function) {
	t.Helper()
	if fn == nil {
		t.Fatalf("%s: missing managed setup", dir)
	}
	runSnapshotFixture(t, dir, fixture, code, fn)
}

func checkSnapshotFixture(t *testing.T, dir string, fixture, code []byte) {
	t.Helper()
	runSnapshotFixture(t, dir, fixture, code, nil)
}

// Compare snapshot searches against independently stored managed frames.
func runSnapshotFixture(t *testing.T, dir string, probe, code []byte, ref *ssa.Function) {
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

// Emit only managed code so a typed machine cannot end up comparing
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

func typedSettings(fn *ssa.Function) (compiler.Config, error) {
	a, err := analyze(fn, ModelConfig{})
	if err != nil {
		return compiler.Config{}, err
	}
	return typedConfig(fn, &a)
}

func snapshotSource(fn *ssa.Function, shared bool) (src compiler.Source, err error) {
	defer recoverCompilation(fn, &err)
	a, err := analyze(fn, ModelConfig{SharedMemory: shared})
	if err != nil {
		return nil, err
	}
	return emitTypedTemplate(fn, &a)
}

func compileSnapshot(fn *ssa.Function) ([]byte, error) {
	return formattedSnapshot(snapshotSource(fn, false))
}

func emitSnapshot(fn *ssa.Function, a *analysis) ([]byte, error) {
	return formattedSnapshot(emitTypedTemplate(fn, a))
}

// Private layout probes refer to unprefixed declarations.
func formattedSnapshot(src compiler.Source, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	return format.Source(src.Bind(""))
}

func referenceSource(pkg string, shapes frameShapes, index setupIndex) []byte {
	return append(shapes.source(pkg), index.source()...).Bind("")
}

// An empty selection and an explicit Skip both exit successfully.
// Require the named test to start and pass, including its subtests.
func runSelection(t *testing.T, dir, bin, name string) (outcome, diagnostic string) {
	t.Helper()
	// testing matches each slash-delimited component independently.
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parts[i] = "^" + regexp.QuoteMeta(part) + "$"
	}
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin,
		"-test.v=test2json", "-test.run="+strings.Join(parts, "/"))
	return collectTestResult(cmd, dir, name)
}

// A name in a batch must select one top-level test. Subtest paths
// need a separate filter for each component, as in runSelection.
func topLevelTests(t *testing.T, names []string) string {
	t.Helper()
	if len(names) == 0 {
		t.Fatal("empty test selection")
	}
	seen := map[string]bool{}
	for _, name := range names {
		if !token.IsIdentifier(name) || seen[name] {
			t.Fatalf("invalid or duplicate test name %q", name)
		}
		seen[name] = true
	}
	return "^(" + strings.Join(names, "|") + ")$"
}

// Run every test in an overlaid package. The expected tests are assertions
// about what the overlay added. A missing file can leave go test successful.
func checkOverlaySuite(t *testing.T, dir string, names ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-count=1", ".")
	result, log := collectTestResult(cmd, dir, names...)
	if result != "pass" {
		t.Fatalf("%s %v: %s\n%s", dir, names, result, log)
	}
}

func collectTestResult(cmd *exec.Cmd, dir string, names ...string) (outcome, diagnostic string) {
	return collectTestEvents(cmd, dir, "pass", map[string]bool{}, names...)
}

// A failed build or a different test can produce the same diagnostic as
// the expected failure. Require the named test to start and fail.
func requireTestFailure(t *testing.T, cmd *exec.Cmd, dir, name string) string {
	t.Helper()
	outcome, log := collectTestEvents(cmd, dir, "fail", map[string]bool{}, name)
	if outcome != "fail" {
		t.Fatalf("%s %s: %s\n%s", dir, name, outcome, log)
	}
	return log
}

func collectTestEvents(cmd *exec.Cmd, dir, want string, matched map[string]bool, names ...string) (outcome, diagnostic string) {
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	var skipped bool
	ran := map[string]bool{}
	var log strings.Builder
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var event struct{ Test, Action, Output string }
		if err := dec.Decode(&event); err == io.EOF {
			break
		} else if err != nil {
			return "mismatch", fmt.Sprintf("%v\n%s", err, out)
		}
		log.WriteString(event.Output)
		switch event.Action {
		case "run":
			ran[event.Test] = true
		case want:
			if event.Test != "" {
				matched[event.Test] = true
			}
		}
		if event.Action == "skip" && event.Test != "" {
			skipped = true
		}
	}
	switch {
	case (runErr != nil) != (want == "fail"):
		return "mismatch", fmt.Sprintf("%v\n%s%s", runErr, stderr.String(), log.String())
	case skipped:
		return "skip", log.String()
	}
	for _, name := range names {
		if !ran[name] {
			return "missing", fmt.Sprintf("%s did not run\n%s", name, log.String())
		}
		if !matched[name] {
			return "mismatch", log.String()
		}
	}
	return want, log.String()
}

func TestCompiledSelection(t *testing.T) {
	const key = "SCHEDTEST_STUDY_SELECTION_PROBE"
	switch os.Getenv(key) {
	case "pass":
		return
	case "wrong":
		t.Fatal("planted wrong answer")
	case "skip":
		t.Skip()
	case "partial":
		t.Run("case", func(t *testing.T) { t.Skip() })
		return
	case "comparison":
		t.Run("compiled", func(t *testing.T) {})
		t.Run("compare", func(t *testing.T) { t.Skip("probe") })
		return
	case "row":
		t.Run("item.1", func(t *testing.T) {
			t.Run("ok", func(t *testing.T) {})
			t.Run("ok-extra", func(t *testing.T) { t.Fatal("wrong suffix") })
			t.Run("wrong", func(t *testing.T) { t.Fatal("planted wrong answer") })
		})
		t.Run("itemX1", func(t *testing.T) { t.Fatal("unquoted pattern") })
		t.Run("other-item.1", func(t *testing.T) { t.Fatal("wrong prefix") })
		return
	}
	if os.Getenv(key) != "" {
		t.Fatal("unknown selection probe")
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(key, "wrong")
	for _, tc := range []struct{ name, want string }{
		{t.Name(), "fail"}, {t.Name() + "Missing", "missing"},
	} {
		cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json", "-test.run=^"+t.Name()+"$")
		if got, log := collectTestEvents(cmd, ".", "fail", map[string]bool{}, tc.name); got != tc.want {
			t.Fatalf("%s: got %s, want %s\n%s", tc.name, got, tc.want, log)
		}
	}
	for _, tc := range []struct{ probe, suffix, want, detail string }{
		{"pass", "", "pass", ""},
		{"wrong", "", "mismatch", "planted wrong answer"},
		{"skip", "", "skip", ""},
		{"partial", "", "skip", "/case"},
		{"absent", "Missing", "missing", "Missing"},
		{"row", "/item.1/ok", "pass", ""},
		{"row", "/item.1/wrong", "mismatch", "planted wrong answer"},
		{"row", "/item.1/absent", "missing", "/item.1/absent"},
		{"skip", "/child", "skip", ""},
		{"comparison", "/compare", "skip", "probe"},
		{"comparison", "/removed", "missing", "/removed"},
		{"comparison", "/compiled", "pass", ""},
	} {
		t.Setenv(key, tc.probe)
		name := t.Name() + tc.suffix
		got, diagnostic := runSelection(t, ".", bin, name)
		if got != tc.want || !strings.Contains(diagnostic, tc.detail) {
			t.Errorf("%s %s: got %s, want %s with %q\n%s", tc.probe, name, got, tc.want, tc.detail, diagnostic)
		}
	}
}

func requireTest(t *testing.T, dir, bin, name string) string {
	t.Helper()
	result, log := runSelection(t, dir, bin, name)
	if result != "pass" {
		t.Fatalf("%s %s: %s\n%s", dir, name, result, log)
	}
	return log
}

func runSuite(t *testing.T, dir, bin string, names ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "tool", "test2json", bin, "-test.v=test2json")
	if result, log := collectTestResult(cmd, dir, names...); result != "pass" {
		t.Fatalf("%s %v: %s\n%s", dir, names, result, log)
	}
}
