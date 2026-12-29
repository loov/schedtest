package schedtest

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// Compare a model-only source variant with a whole-package Go overlay.
// The first keeps the test callback and the default setup unchanged.
func TestStudySourceVariants(t *testing.T) {
	const dir = "internal/ssac/testdata/variants"
	t.Run("interpreter", func(t *testing.T) { studyGoTest(t, dir, "TestControlModel") })
	t.Run("model", func(t *testing.T) {
		guardBoundary(t, map[string]string{})
		studyGoTest(t, dir, "TestVariants", "TestMutation", "TestVariantHandles", "TestVariantHandleHelper", "TestUnusedVariantCallback", "TestReplacements", "TestOrdinary", "TestMoved", "TestEditedLiteral", "TestMethods", "TestControls", "TestWords", "TestSentinels")
	})
	t.Run("layout", func(t *testing.T) {
		guardBoundary(t, map[string]string{})
		studyGoTest(t, dir, "TestLayout", "TestNestedLayout")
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

// An unused sentinel declaration can otherwise duplicate all the code
// in a package. Exercise the builder as well as running the child, where
// two independently emitted machines could have the same behavior.
func TestUnusedSentinelVariant(t *testing.T) {
	const dir = "internal/ssac/testdata/variants"
	pkg := studyPackage(t, dir)
	cfg := ModelConfig{Sentinels: []string{"io/fs.ErrNotExist", "os.ErrNotExist", "variants.firstError", "variants.aliasError", "variants.emptyError", "variants.secondError"}}
	source, err := sourceConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := gosource.List(dir)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := meta.TestFiles(meta.TestGoFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	v := loadVariant(pkg, meta, paths, source, nil)
	for _, tc := range []struct {
		name  string
		reuse bool
	}{
		{"setup", true}, {"withInput", true}, {"identities", false},
	} {
		src, reuse, err := v.machine(pkg.Func(tc.name))
		if err != nil || reuse != tc.reuse || (len(src) == 0) != tc.reuse {
			t.Fatal(tc.name, len(src), reuse, err)
		}
	}
}

// A replacement temporarily rewrites calls. A later configuration and
// the ordinary machine must still see the host's original targets.
func TestVariantPackageReuse(t *testing.T) {
	const dir = "internal/ssac/testdata/variants"
	pkg := studyPackage(t, dir)
	fn := pkg.Func("setup")
	before, err := boundaryCode(fn)
	if err != nil {
		t.Fatal(err)
	}
	for _, replacement := range []string{"three", "four", "three"} {
		src, err := sourceConfig(ModelConfig{Replace: map[string]string{"variants.count": replacement}})
		if err != nil {
			t.Fatal(err)
		}
		v := loadVariant(pkg, gosource.Package{}, nil, src, nil)
		if v.pkg != pkg {
			t.Fatal("reloaded unedited package")
		}
		if _, _, err := v.machine(fn); err != nil {
			t.Fatal(err)
		}
		after, err := boundaryCode(fn)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("replacement %s changed host", replacement)
		}
	}
}
