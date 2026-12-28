package schedtest

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Compare a model-only source variant with a whole-package Go overlay.
// The first keeps the test callback and the default setup unchanged.
func TestStudySourceVariants(t *testing.T) {
	const dir = "internal/ssac/testdata/variants"
	t.Run("interpreter", func(t *testing.T) { studyGoTest(t, dir, "TestControlModel") })
	t.Run("model", func(t *testing.T) {
		guardBoundary(t, map[string]string{})
		studyGoTest(t, dir, "TestVariants", "TestReplacements", "TestOrdinary", "TestMoved", "TestMethods", "TestControls", "TestWords", "TestSentinels")
	})
	t.Run("package", func(t *testing.T) {
		pkg, err := filepath.Abs(dir)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "count.go")
		studyWrite(t, path, []byte("package variants\nimport \"strconv\"\nfunc count() int {return strconv.IntSize/32+3}\n"))
		guardBoundary(t, map[string]string{filepath.Join(pkg, "count.go"): path, filepath.Join(pkg, "suite_test.go"): filepath.Join(pkg, "suite.txt")})
		studyGoTest(t, dir, "TestChangedPackage")
		cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-json", "-run", "^TestChangedConfig$", ".")
		result, log := studyTestResult(cmd, dir, "TestChangedConfig")
		if result != "mismatch" || !strings.Contains(log, "declared source variants changed") || strings.Contains(log, "callback ran with changed declarations") {
			t.Fatalf("%s\n%s", result, log)
		}
	})
}
