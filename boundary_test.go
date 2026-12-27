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
	out, err := testBoundary(t, ".")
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
