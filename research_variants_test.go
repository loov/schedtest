package schedtest

import (
	"path/filepath"
	"strings"
	"testing"
)

// Compare a model-only source variant with a whole-package Go overlay.
// The first keeps the test callback and the default setup unchanged.
func TestStudySourceVariants(t *testing.T) {
	const dir = "internal/ssac/testdata/variants"
	t.Run("model", func(t *testing.T) {
		guardBoundary(t, map[string]string{})
		out := studyRun(t, dir, "go", "test", "-count=1", "-v", "-run", "^Test(Variants|Replacements|Ordinary)$", ".")
		for _, name := range []string{"TestVariants", "TestReplacements", "TestOrdinary"} {
			if !strings.Contains(out, "--- PASS: "+name+" (") {
				t.Fatal(out)
			}
		}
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
	})
}
