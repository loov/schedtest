package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// overlayModule writes a module that uses this checkout of schedtest and
// changes into it.
func overlayModule(t *testing.T, files map[string]string) {
	t.Helper()
	t.Setenv("GOFLAGS", "-mod=mod")
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	files["go.mod"] = "module example.test/overlay\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => " + root + "\n"
	for name, data := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// testOverlay prepares the overlay for the current module and runs its
// tests with it.
func testOverlay(t *testing.T) (string, error) {
	t.Helper()
	path, _, err := TestOverlay(".", t.TempDir(), false)
	if err != nil {
		return "", err
	}
	if path == "" {
		t.Fatal("no overlay")
	}
	out, err := exec.Command("go", "test", "-count=1", "-overlay="+path, ".").CombinedOutput()
	return string(out), err
}

const overlayBox = `package box
import "sync"
type Box struct{ mu sync.Mutex; n int }
func (b *Box) Add(n int) int {b.mu.Lock();defer b.mu.Unlock();b.n+=n;return b.n}
func (b *Box) put(){ b.mu.Lock(); defer b.mu.Unlock(); b.n++ }
`

const overlayNative = `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:native
func TestNative(t *testing.T) {
	gates := 0
	schedtest.Search(t, func(r *schedtest.Run) {
		var b Box
		r.Before = func(c schedtest.Choice){if c.Label=="Box.Add"{gates++}}
		r.Go(func(a *schedtest.Actor){ b.Add(1) })
	}, schedtest.Options{Exact:true})
	if gates == 0 { t.Fatal("native call was not wrapped") }
}
`

// TestOverlayNativeAndScenario checks that one package can use native
// wrappers and generated scenarios, even with a stale generated file on disk.
func TestOverlayNativeAndScenario(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":         overlayBox,
		"native_test.go": overlayNative,
		"fill_test.go": `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:scenario Fill Box.put*2
func TestFill(t *testing.T){newFill().Test(t, schedtest.Options{})}
`,
		DefaultOutput: header + "\npackage box\nvar _ = stale\n",
	})
	if out, err := testOverlay(t); err != nil {
		t.Fatal(err, out)
	}
}

// TestOverlayExternalNative checks that native directives in external test
// packages are not ignored.
func TestOverlayExternalNative(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":         overlayBox,
		"native_test.go": strings.Replace(overlayNative, "package box", "package box_test", 1),
	})
	_, _, err := TestOverlay(".", t.TempDir(), false)
	if err == nil || !strings.Contains(err.Error(), "external test") {
		t.Fatal("expected external native tests to be rejected", err)
	}
}

// TestStageNames checks that staged files never overwrite each other and that
// a destination cannot be replaced twice.
func TestStageNames(t *testing.T) {
	dir := t.TempDir()
	replace := map[string]string{}
	for _, dst := range []string{"a_test.go", "b_test.go"} {
		if err := stage(dir, dst, []byte(dst), replace); err != nil {
			t.Fatal(err)
		}
	}
	if replace["a_test.go"] == replace["b_test.go"] {
		t.Fatal("shared staged file", replace)
	}
	if err := stage(dir, "a_test.go", nil, replace); err == nil {
		t.Fatal("staged a destination twice")
	}
	if data, err := os.ReadFile(replace["a_test.go"]); err != nil || string(data) != "a_test.go" {
		t.Fatal("overwrote staged file", err)
	}
}
