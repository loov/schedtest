package native

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

func TestNativeOverlayPackages(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":         overlayBox,
		"native_test.go": overlayNative,
		"second_test.go": strings.Replace(overlayNative, "TestNative(", "TestSecond(", 1),
		"other/box.go":   overlayBox,
	})
	if path, err := Overlay(gosource.Build{}, "./other", t.TempDir()); err != nil || path != "" {
		t.Fatalf("package without gates got overlay %q, error %v", path, err)
	}
	path, err := Overlay(gosource.Build{}, "./...", t.TempDir())
	if err != nil || path == "" {
		t.Fatalf("overlay %q, error %v", path, err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "test", "-count=1", "-overlay="+path, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestNativeOverlayRejectsUngatedCalls(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":         overlayBox,
		"native_test.go": strings.Replace(overlayNative, "b.Add(1)", "go b.Add(1)", 1),
	})
	_, err := Overlay(gosource.Build{}, ".", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "native_test.go:") || !strings.Contains(err.Error(), "go statements") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
}

func TestNativeCgoDirectives(t *testing.T) {
	for _, cgo := range []bool{false, true} {
		pkg := gosource.Package{Dir: t.TempDir()}
		if cgo {
			pkg.CgoFiles = []string{"box.go"}
		} else {
			pkg.GoFiles = []string{"box.go"}
		}
		const src = "package box\n//schedtest:native\nfunc call() {}\n"
		if err := os.WriteFile(filepath.Join(pkg.Dir, "box.go"), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		if err := stageNative(pkg, t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "box.go:2:") {
			t.Errorf("cgo %t: missing directive diagnostic, got %v", cgo, err)
		}
	}
}
