package gosource

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"testing"
)

// TestFlagsFrom keeps the build settings that select files.
func TestFlagsFrom(t *testing.T) {
	settings := []debug.BuildSetting{
		{Key: "-tags", Value: "foo,bar"},
		{Key: "-race", Value: "true"},
		{Key: "-msan", Value: "false"},
		{Key: "-trimpath", Value: "true"},
		{Key: "CGO_ENABLED", Value: "0"},
		{Key: "GOOS", Value: "plan9"},
	}
	if got, want := flagsFrom(settings), []string{"-tags=foo,bar", "-race"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if got, want := envFrom(settings), []string{"CGO_ENABLED=0"}; !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

// writeModule writes a throwaway module and returns its directory.
func writeModule(t *testing.T, files map[string]string) string {
	dir := t.TempDir()
	for name, data := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestResolveErrors reports what go list found wrong instead of a bare
// exit status or an empty file list.
func TestResolveErrors(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod":       "module m\n\ngo 1.22\n",
		"a/a.go":       "package a\n\nimport _ \"m/missing\"\n",
		"b/b.go":       "package b\n\nimport _ \"m/a\"\n",
		"c/c.go":       "package c\n",
		"c/c_test.go":  "package c\n",
		"c/x_test.go":  "package c_test\n",
		"c/skip_go.go": "//go:build ignore\n\npackage c\n",
	})
	if _, err := Resolve(dir, "./a"); err == nil || !strings.Contains(err.Error(), "m/missing") {
		t.Fatal(err)
	}
	if _, err := Resolve(dir, "./b"); err == nil || !strings.Contains(err.Error(), "m/missing") {
		t.Fatal(err)
	}
	if _, err := Resolve(dir, "./nothing"); err == nil || !strings.Contains(err.Error(), "./nothing") {
		t.Fatal(err)
	}
	pkg, err := List(filepath.Join(dir, "c"))
	if err != nil {
		t.Fatal(err)
	}
	if pkg.ImportPath != "m/c" || pkg.Module.GoVersion != "1.22" || !slices.Equal(pkg.GoFiles, []string{"c.go"}) {
		t.Fatal(pkg)
	}
	if _, err := pkg.TestFiles("skip_go.go"); err == nil {
		t.Fatal("inactive file accepted")
	}
	files, err := pkg.TestFiles("x_test.go")
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
}

// TestImporterError names the failing import and why go list failed.
func TestImporterError(t *testing.T) {
	dir := writeModule(t, map[string]string{"go.mod": "module m\n\ngo 1.22\n"})
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "x.go", "package x\nimport _ \"m/missing\"\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	imp := Importer(dir, fset, []*ast.File{file})
	if _, err := imp.Import("m/missing"); err == nil || !strings.Contains(err.Error(), "m/missing") || strings.Contains(err.Error(), "open :") {
		t.Fatal(err)
	}
}

// TestImporterLists checks that Resolve answers from the Importer's go
// list call for the packages it covered, without starting go again.
func TestImporterLists(t *testing.T) {
	dir := writeModule(t, map[string]string{
		"go.mod":         "module m\n\ngo 1.22\n",
		"inner/inner.go": "package inner\n\nimport _ \"slices\"\n",
	})
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "x.go", "package x\nimport _ \"m/inner\"\n", 0)
	if err != nil {
		t.Fatal(err)
	}
	Importer(dir, fset, []*ast.File{file})
	t.Setenv("PATH", "")
	for _, path := range []string{"m/inner", "slices"} {
		pkg, err := Resolve(dir, path)
		if err != nil || len(pkg.GoFiles) == 0 {
			t.Errorf("%s: got %v, %v", path, pkg.GoFiles, err)
		}
	}
	if _, err := Resolve(dir, "maps"); err == nil {
		t.Error("maps was not listed, but Resolve did not run go")
	}
}

// TestCanceledBuild stops go list with its context.
func TestCanceledBuild(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b := Build{Context: ctx}
	if _, err := b.Match("."); !errors.Is(err, context.Canceled) {
		t.Error("Match:", err)
	}
	if _, err := b.List(t.TempDir()); !errors.Is(err, context.Canceled) {
		t.Error("List:", err)
	}
}

// TestSingleGoList keeps every go list call in this package, where the
// context and the build flags of the caller are applied.
func TestSingleGoList(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if filepath.Dir(rel) == filepath.Join("internal", "gosource") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), `"go", "list"`) {
			t.Errorf("%s runs go list directly; use internal/gosource", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
