package schedtest

import (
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
	if err == nil || !strings.Contains(out, "boundary_test.go:") || !strings.Contains(out, "unsupported shared type") {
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
