package schedtest

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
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

func TestRun(t *testing.T) {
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
	if strings.Count(out, "schedtest: compiled scenarios") != 3 || strings.Count(out, "schedtest: building compiled tests") != 1 {
		t.Fatal(out)
	}
}

func TestRunUnsupported(t *testing.T) {
	t.Setenv("BOUNDARY_NEGATIVE", "1")
	out, err := testBoundary(t, "-run", "^TestUnsupported$", ".")
	if err == nil || !strings.Contains(out, "boundary_test.go:") || !strings.Contains(out, "unsupported instruction") {
		t.Fatal(err, out)
	}
}

func TestRunSelection(t *testing.T) {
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

func setTestOverlay(t *testing.T, edits map[string]string) {
	t.Helper()
	// Forward test fixture edits through both go commands.
	data, err := json.Marshal(map[string]any{"Replace": edits})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "overlay.json")
	writeTestFile(t, path, data)
	t.Setenv("GOFLAGS", os.Getenv("GOFLAGS")+" \"-overlay="+path+"\"")
}

func TestRunExternal(t *testing.T) {
	setTestOverlay(t, map[string]string{})
	out, err := testBoundary(t, "-tags=boundarytag", "-run", "^Test(External|Tagged|Compile|RuntimeChoices)$", ".")
	if err != nil || strings.Count(out, "schedtest: compiled scenarios") != 4 {
		t.Fatal(err, out)
	}
	out, err = testBoundary(t, "-tags=boundarytag", "-run", "^TestCase", ".")
	if err != nil || !strings.Contains(out, "schedtest: compiled scenarios") {
		t.Fatal(err, out)
	}
}

func TestRunResult(t *testing.T) {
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

func TestRunTextLimit(t *testing.T) {
	if out, err := testBoundary(t, "-run", "^TestCaseTextLimit$", "."); err != nil {
		t.Fatal(err, out)
	}
}

func TestRunInputs(t *testing.T) {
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

func TestRunExternalOnly(t *testing.T) {
	out, err := testBoundary(t, "-trimpath", "./external")
	if err != nil || !strings.Contains(out, "schedtest: compiled scenarios") {
		t.Fatal(err, out)
	}
}

func TestRunArguments(t *testing.T) {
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

func TestRunReference(t *testing.T) {
	names := []string{"TestCompiledReference", "TestBinding"}
	out, err := testBoundary(t, "-run", "^("+strings.Join(names, "|")+")$", ".")
	if err != nil || !strings.Contains(out, "schedtest: compiled scenarios") {
		t.Fatal(err, out)
	}
	for _, name := range names {
		if !strings.Contains(out, "--- PASS: "+name+" (") {
			t.Fatalf("%s did not pass\n%s", name, out)
		}
	}
}

func TestRunInvalidBinding(t *testing.T) {
	t.Setenv("BOUNDARY_NEGATIVE", "1")
	out, err := testBoundary(t, "-run", "^TestInvalidBinding$", ".")
	if err == nil || !strings.Contains(out, "nil case input") || strings.Contains(out, "schedtest: compiled scenarios") {
		t.Fatal(err, out)
	}
}

func TestRunPanicNilSetting(t *testing.T) {
	setTestOverlay(t, map[string]string{})
	if out, err := testBoundary(t, "-run", "^TestPanicNilSetting$", "."); err != nil {
		t.Fatal(err, out)
	}
}

// This digest covers the actor, label and variant of every choice and
// the instruction budgets of the original TestFrameReference at b884ccc1.
func TestRunFrames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "paths")
	t.Setenv("FRAME_PATHS", path)
	if out, err := testBoundary(t, "-run", "^TestFrameCompiled$", "."); err != nil {
		t.Fatal(err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(data)); got != "79acafdd1b01dbdf6cced2fbf46414755a96b2324740c0da9341cb2e3cc70ae3" {
		t.Fatalf("frame schedules or budgets changed: %s", got)
	}
}

func TestRunInitializers(t *testing.T) {
	setTestOverlay(t, map[string]string{})
	runGoTests(t, "internal/ssac/testdata/initializers", "TestInitializers")
}

// A line directive can move a setup into another directory without
// changing its basename, line or signature.
func TestRunLinePaths(t *testing.T) {
	for _, trim := range []string{"-trimpath=false", "-trimpath=true"} {
		if out, err := testBoundary(t, trim, "../linepaths"); err != nil {
			t.Errorf("%s: %v\n%s", trim, err, out)
		}
	}
}

func TestChildFilterWhitespace(t *testing.T) {
	for _, name := range []string{"Test_A", "Benchmark_A"} {
		for _, sep := range []string{" ", "\t", "\u2003"} {
			pattern := strings.Replace(name, "_", sep, 1) + "/bad|" + name + "/good"
			want := "^" + name + "$/bad|^" + name + "$/good"
			if got, err := childFilter(name, pattern); got != want || err != nil {
				t.Errorf("%q: got %q, %v", pattern, got, err)
			}
		}
	}
}

func TestChildBuildReuse(t *testing.T) {
	var cache childCache
	attempts := 0
	build := func() ([]byte, error) {
		attempts++
		if attempts == 1 {
			return nil, fmt.Errorf("transient build failure")
		}
		return []byte{byte(attempts)}, nil
	}
	if _, err := cache.load("first", build); err == nil {
		t.Fatal("missing failure")
	}
	for _, tc := range []struct {
		key     string
		attempt byte
	}{
		{"first", 2}, {"first", 2}, {"second", 3}, {"first", 4},
	} {
		got, err := cache.load(tc.key, build)
		if err != nil || len(got) != 1 || got[0] != tc.attempt {
			t.Fatalf("%s: got %v, %v", tc.key, got, err)
		}
	}
}

func TestPackageFlag(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-test.run", "-test.fuzz=X"}, ""},
		{[]string{"-test.v", "--test.fuzz", "X"}, "X"},
		{[]string{"-test.fuzz=X", "-test.fuzz="}, ""},
		{[]string{"--", "-test.fuzz=X"}, ""},
	} {
		if got := packageFlag(tc.args, "test.fuzz"); got != tc.want {
			t.Errorf("%v: got %q, want %q", tc.args, got, tc.want)
		}
	}
}
