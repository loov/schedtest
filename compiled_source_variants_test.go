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
func TestCompiledSourceVariants(t *testing.T) {
	const dir = "internal/ssac/testdata/variants"

	t.Run("model", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		runGoTests(t, dir, "TestVariants", "TestMutation", "TestVariantHandles", "TestVariantHandleHelper", "TestUnusedVariantCallback", "TestReplacements", "TestOrdinary", "TestMoved", "TestEditedLiteral", "TestMethods", "TestControls", "TestWords", "TestSentinels")
	})
	t.Run("layout", func(t *testing.T) {
		setTestOverlay(t, map[string]string{})
		runGoTests(t, dir, "TestLayout", "TestNestedLayout")
	})
	t.Run("package", func(t *testing.T) {
		pkg, err := filepath.Abs(dir)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "count.go")
		writeTestFile(t, path, []byte("package variants\nimport \"strconv\"\nfunc count() int {return strconv.IntSize/32+3}\n"))
		setTestOverlay(t, map[string]string{filepath.Join(pkg, "count.go"): path, filepath.Join(pkg, "suite_test.go"): filepath.Join(pkg, "suite.txt")})
		runGoTests(t, dir, "TestChangedPackage")
		cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-json", "-run", "^TestChangedConfig$", ".")
		result, log := collectTestResult(cmd, dir, "TestChangedConfig")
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
	pkg := loadTestPackage(t, dir)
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
		r := setupRequest{host: pkg.Func(tc.name), variant: v, specialize: true}
		layout, err := r.layout(frameShapes{})
		src, reuse := layout.fixed, layout.unchanged
		if err != nil || reuse != tc.reuse || (len(src) == 0) != tc.reuse {
			t.Fatal(tc.name, len(src), reuse, err)
		}
	}
}

// A replacement temporarily rewrites calls. A later configuration and
// the ordinary machine must still see the host's original targets.
func TestVariantPackageReuse(t *testing.T) {
	const dir = "internal/ssac/testdata/variants"
	pkg := loadTestPackage(t, dir)
	fn := pkg.Func("setup")
	before, err := compileFixedSetup(fn)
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
		r := setupRequest{host: fn, variant: v, specialize: true}
		if layout, err := r.layout(frameShapes{}); err != nil || len(layout.fixed) == 0 {
			t.Fatalf("specializing %s returned %d bytes, %v", replacement, len(layout.fixed), err)
		}
		after, err := compileFixedSetup(fn)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Fatalf("replacement %s changed host", replacement)
		}
	}
}
