package schedtest

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const boundaryDir = "internal/ssac/testdata/boundary"

func testBoundary(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", append([]string{"test", "-count=1", "-v"}, args...)...)
	cmd.Dir = boundaryDir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestRunTest(t *testing.T) {
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	dir := t.TempDir()
	t.Setenv("BOUNDARY_RECORD", dir)
	t.Setenv("BOUNDARY_NEGATIVE", "")
	out, err := testBoundary(t, "-run", "^Test(Counter|Inline|Ordinary)$", ".")
	if err != nil {
		t.Fatal(err, out)
	}
	for _, name := range []string{"TestCounter", "TestInline", "TestOrdinary"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err, out)
		}
	}
	if strings.Count(out, "schedtest: compiled SSA runner") != 3 || strings.Count(out, "schedtest: building compiled tests") != 1 {
		t.Fatal(out)
	}
}

func TestRunTestUnsupported(t *testing.T) {
	t.Setenv("BOUNDARY_NEGATIVE", "1")
	out, err := testBoundary(t, "-run", "^TestUnsupported$", ".")
	if err == nil || !strings.Contains(out, "boundary_test.go:") || !strings.Contains(out, "unsupported instruction") {
		t.Fatal(err, out)
	}
}

func TestRunTestSelection(t *testing.T) {
	t.Setenv("BOUNDARY_SELECT", "1")
	out, err := testBoundary(t, "-short", "-run", "^TestGroup$/(left|skipped)$|^TestOrdinary$/right", "-skip", "TestGroup/skipped", ".")
	if err != nil || !strings.Contains(out, "TestGroup/left") || strings.Contains(out, "TestGroup/right") || strings.Contains(out, "TestGroup/skipped") {
		t.Fatal(err, out)
	}
}

func TestChildFilter(t *testing.T) {
	for _, tc := range []struct{ pattern, want string }{
		{"", "^TestGroup$"},
		{"Test/first|TestGroup/second", "^TestGroup$/first|^TestGroup$/second"},
		{"Group/[a|b]/(c/d)|Other/z", "^TestGroup$/[a|b]/(c/d)"},
		{"[T/|]estGroup/x", "^TestGroup$/x"},
		{"Other/z|Group/(a|b)/c", "^TestGroup$/(a|b)/c"},
		{"Other/z|Group/x\\|y", "^TestGroup$/x\\|y"},
		{"TestGro(up|und)/x|Group/y", "^TestGroup$/x|^TestGroup$/y"},
		{"/sub", "^TestGroup$/sub"},
	} {
		got, err := childFilter("TestGroup", tc.pattern)
		if err != nil || got != tc.want {
			t.Errorf("%q: got %q, %v, want %q", tc.pattern, got, err, tc.want)
		}
	}
}

func guardBoundary(t *testing.T, edits map[string]string) {
	t.Helper()
	// Keep the runner traps in both builds, even though the second
	// go command also needs its own overlay for the generated files.
	guardRunners(t, edits)
	data, err := json.Marshal(map[string]any{"Replace": edits})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "overlay.json")
	studyWrite(t, path, data)
	t.Setenv("GOFLAGS", os.Getenv("GOFLAGS")+" \"-overlay="+path+"\"")
}

func TestRunTestExternal(t *testing.T) {
	guardBoundary(t, map[string]string{})
	out, err := testBoundary(t, "-tags=boundarytag", "-run", "^Test(External|Tagged|Compile|RuntimeChoices)$", ".")
	if err != nil || strings.Count(out, "schedtest: compiled SSA runner") != 4 {
		t.Fatal(err, out)
	}
	out, err = testBoundary(t, "-tags=boundarytag", "-run", "^TestCase", ".")
	if err != nil || !strings.Contains(out, "schedtest: compiled SSA runner") {
		t.Fatal(err, out)
	}
}

func TestRunTestResult(t *testing.T) {
	for _, tc := range []struct{ mode, want string }{
		{"missing", "compiled test TestResult failed"},
		{"cleanup", "cleanup failure"},
		{"skip", "--- SKIP: TestResult"},
		{"scenario", "boundary panic"},
		{"duplicate", "put each scenario on its own line"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv("BOUNDARY_MASK", tc.mode)
			out, err := testBoundary(t, "-run", "^TestResult$", ".")
			if (err == nil) != (tc.mode == "skip") || !strings.Contains(out, tc.want) {
				t.Fatal(err, out)
			}
		})
	}
}

func TestRunTestTextLimit(t *testing.T) {
	if out, err := testBoundary(t, "-run", "^TestCaseTextLimit$", "."); err != nil {
		t.Fatal(err, out)
	}
}

func TestRunTestInputs(t *testing.T) {
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	// Leave result caching on. The child alone observes this variable.
	run := func(value string) (string, error) {
		t.Helper()
		t.Setenv("BOUNDARY_INPUT", value)
		cmd := exec.CommandContext(t.Context(), "go", "test", "-run", "^TestInput$", ".")
		cmd.Dir = boundaryDir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := run("first"); err != nil {
		t.Fatal(err, out)
	}
	if out, err := run("second"); err == nil || !strings.Contains(out, "changed input") {
		t.Fatal("stale child result", err, out)
	}
}

func TestRunTestExternalOnly(t *testing.T) {
	out, err := testBoundary(t, "-trimpath", "./external")
	if err != nil || !strings.Contains(out, "schedtest: compiled SSA runner") {
		t.Fatal(err, out)
	}
}

func TestRunTestArguments(t *testing.T) {
	t.Setenv("BOUNDARY_ARGS", "1")
	out, err := testBoundary(t, "-run", "^TestArguments$", "-cpu=2", ".", "-args", "-enabled", "--value=first", "-value", "-test.run=other", "--", "plain", "-test.run=last")
	if err != nil {
		t.Fatal(err, out)
	}
}

func TestBoundaryCacheEntry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entry")
	a := boundaryCache{path, [32]byte{1}}
	b := boundaryCache{path, [32]byte{2}}
	a.write([]byte("binary"))
	if got := a.read(); string(got) != "binary" || b.read() != nil {
		t.Fatal("wrong build", got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	for _, n := range []int{0, 40, len(data) - 1, len(data)} {
		if err := os.WriteFile(path, data[:n], 0600); err != nil {
			t.Fatal(err)
		}
		if a.read() != nil {
			t.Fatalf("used damaged entry of length %d", n)
		}
	}
	// Different test processes may finish compiling different inputs
	// at the same time. A miss is fine, another build's bytes are not.
	for name, c := range map[string]boundaryCache{"a": a, "b": b} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for range 20 {
				c.write(c.key[:])
				if got := c.read(); got != nil && string(got) != string(c.key[:]) {
					t.Fatalf("mixed builds: %x", got)
				}
			}
		})
	}
}

// Run the original mutation tests through one boundary, including the
// table's dynamic selection of a different setup in each subtest.
func TestRunTestMutations(t *testing.T) {
	const dir = "internal/modeltest"
	target, err := filepath.Abs(dir + "/compiled_mutations_test.go")
	if err != nil {
		t.Fatal(err)
	}
	source, err := filepath.Abs("internal/ssac/testdata/fixed/mutations.txt")
	if err != nil {
		t.Fatal(err)
	}
	guardBoundary(t, map[string]string{target: source})
	t.Setenv("SCHEDTEST_SSA_CACHE", t.TempDir())
	out := studyRun(t, dir, "go", "test", "-count=1", "-v", "-run", "^TestCompiledMutations$", ".")
	if strings.Count(out, "--- PASS: TestCompiledMutations/") != 5 {
		t.Fatal(out)
	}
}

func TestRunTestReference(t *testing.T) {
	if out, err := testBoundary(t, "-run", "^TestModelReference$", "."); err != nil || !strings.Contains(out, "--- PASS: TestModelReference") {
		t.Fatal(err, out)
	}
	guardBoundary(t, map[string]string{})
	out, err := testBoundary(t, "-run", "^TestCompiledReference$", ".")
	if err != nil || !strings.Contains(out, "schedtest: compiled SSA runner") {
		t.Fatal(err, out)
	}
}

func TestRunTestPanicNilSetting(t *testing.T) {
	guardBoundary(t, map[string]string{})
	if out, err := testBoundary(t, "-run", "^TestPanicNilSetting$", "."); err != nil {
		t.Fatal(err, out)
	}
}

// Compare every label, choice and actor across the same searches in
// separate binaries. Trap both old dispatchers and the value evaluator.
func TestRunTestFrames(t *testing.T) {
	run := func(name string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "paths")
		t.Setenv("FRAME_PATHS", path)
		if out, err := testBoundary(t, "-run", "^TestFrame"+name+"$", "."); err != nil {
			t.Fatal(err, out)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	want := run("Reference")
	guardBoundary(t, map[string]string{})
	if got := run("Compiled"); got != want {
		t.Fatalf("compiled schedules differ (%d bytes, want %d)", len(got), len(want))
	}
}

func TestRunTestInitializers(t *testing.T) {
	guardBoundary(t, map[string]string{})
	studyGoTest(t, "internal/ssac/testdata/initializers", "TestInitializers")
}
