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

// A saved plan can register itself even in an external test package.
// Formatting or mixing in an encoder must not bypass the stale-plan check.
func TestNativeOverlaySavedFiles(t *testing.T) {
	const helper = "func encode(b *Box, s *State) {}\n"
	for _, tc := range []struct {
		name, file, pkg, body string
		allow                 bool
	}{
		{"external", "old_test.go", "box_test", "type frame struct{}\n", false},
		{"mixed", "old_test.go", "box", helper + "  type frame struct{}\n", false},
		{"alias", "old.go", "box", helper + " type frame = Box\n", false},
		{"registration", "old_test.go", "box", helper + "func init() {}\n", false},
		{"method", "old_test.go", "box", "func (b *Box) step() {}\n", false},
		{"encoder", "old_test.go", "box", helper, true},
		{"wrapper", "old_test.go", "box", "func call(a *Actor, b *Box, n int) int { return n }\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			overlayModule(t, map[string]string{
				"box.go": "package box\ntype Box struct{}\ntype State struct{}\ntype Actor struct{}\n",
				tc.file:  header + "\r\npackage " + tc.pkg + "\n" + tc.body,
			})
			_, err := NativeOverlay(gosource.Build{}, ".", t.TempDir())
			if tc.allow {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.file+":1:") {
				t.Fatalf("missing saved plan diagnostic: %v", err)
			}
		})
	}
}
