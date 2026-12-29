package compiler

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// Using the old constructor name makes a second, generated declaration
// fail to compile. Only the two native test files may be rewritten.
func TestNativeOverlayWithoutPlans(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":         overlayBox + "//schedtest:scenario Fill Box.put*2\nfunc newFill() {}\n",
		"native_test.go": overlayNative,
		"second_test.go": strings.Replace(overlayNative, "TestNative(", "TestSecond(", 1),
		"other/box.go":   overlayBox + "//schedtest:scenario Fill Box.put*2\n",
	})
	if path, err := NativeOverlay(gosource.Build{}, "./other", t.TempDir()); err != nil || path != "" {
		t.Fatalf("package without gates got overlay %q, error %v", path, err)
	}
	path, err := NativeOverlay(gosource.Build{}, "./...", t.TempDir())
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
	_, err := NativeOverlay(gosource.Build{}, ".", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "native_test.go:") || !strings.Contains(err.Error(), "go statements") {
		t.Fatalf("missing source diagnostic: %v", err)
	}
}
