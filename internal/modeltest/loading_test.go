package modeltest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestLoading runs the packages in testdata/loading as their own module.
// Each checks that the interpreter loads the same program the Go tool
// compiled: build tags, external tests, file language versions and
// package names that collide with the standard library.
func TestLoading(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go test in a separate module")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/loading")); err != nil {
		t.Fatal(err)
	}
	mod := fmt.Sprintf("module loading\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-mod=mod", "-count=1", "-tags=schedtestprobe", "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
