package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/compiler"
)

// TestDefaultGeneration generates a plan at the default path and runs it in a
// temporary Go package.
func TestDefaultGeneration(t *testing.T) {
	t.Setenv("GOFLAGS", "-mod=mod")
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	run := func(dir string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command("go", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}
	const source = `package box
import "sync"

type Box struct{ mu sync.Mutex; n int }

func (b *Box) Put(){ b.mu.Lock(); defer b.mu.Unlock(); b.n++ }
`
	for name, data := range map[string]string{
		"go.mod": fmt.Sprintf("module example.test/box\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root),
		"box.go": source,
		"box_sched_test.go": `package box
import ("testing"; "github.com/loov/schedtest")

` + "//go:generate go run github.com/loov/schedtest/cmd/schedgen" + `
//schedtest:scenario Fill Box.Put*2

func TestFill(t *testing.T){
	p := newFill()
	p.Check = func(s fillState) error {
		if s.World.n > 2 { return schedtest.Violation("too many puts") }
		return nil
	}
	p.Test(t, schedtest.Options{})
}
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	deps := run(dir, "list", "-deps", ".")
	api := run(dir, "doc", "-all", ".")
	run(dir, "generate", ".")
	generated := read(compiler.DefaultOutput)
	run(dir, "generate", ".")
	if !bytes.Equal(generated, read(compiler.DefaultOutput)) {
		t.Fatal("regeneration changed the output")
	}
	if string(read("box.go")) != source {
		t.Fatal("generation changed box.go")
	}
	if got := run(dir, "list", "-deps", "."); !bytes.Equal(got, deps) || bytes.Contains(got, []byte("github.com/loov/schedtest")) {
		t.Fatalf("production dependencies changed\n%s", got)
	}
	if got := run(dir, "doc", "-all", "."); !bytes.Equal(got, api) {
		t.Fatalf("production API changed\n%s", got)
	}
	file, err := parser.ParseFile(token.NewFileSet(), compiler.DefaultOutput, generated, 0)
	if err != nil {
		t.Fatal(err)
	}
	for name := range file.Scope.Objects {
		if ast.IsExported(name) {
			t.Errorf("exported declaration %s", name)
		}
	}
	run(dir, "build", ".")
	run(dir, "test", ".")
}

// TestRun checks usage errors, -explain and the refusal to overwrite a file
// that schedgen did not generate.
func TestRun(t *testing.T) {
	t.Setenv("GOFLAGS", "-mod=mod")
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	for name, data := range map[string]string{
		"go.mod":            fmt.Sprintf("module example.test/box\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root),
		"box.go":            "package box\nimport \"sync\"\ntype Box struct{ mu sync.Mutex; n int }\nfunc (b *Box) Put(){ b.mu.Lock(); defer b.mu.Unlock(); b.n++ }\n",
		"box_sched_test.go": "package box\n//schedtest:scenario Fill Box.Put*2\n",
	} {
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		args       []string
		code       int
		stdout     string
		stderr     string
		unexpected string
	}{
		{args: []string{"-h"}, code: 0, stderr: "-native"},
		{args: []string{"box.go"}, code: 2, stderr: "unexpected arguments"},
		{args: []string{"-in", ""}, code: 2, stderr: "-in is empty"},
		{args: []string{"-in", "box.go", "-out", filepath.Join(dir, "box.go")}, code: 2, stderr: "would replace the input"},
		{args: []string{"-explain"}, code: 0, stdout: "selects Box.Put"},
	} {
		var stdout, stderr bytes.Buffer
		code := run(tc.args, &stdout, &stderr)
		if code != tc.code || !strings.Contains(stdout.String(), tc.stdout) || !strings.Contains(stderr.String(), tc.stderr) {
			t.Errorf("%q: status %d\nstdout: %s\nstderr: %s", tc.args, code, &stdout, &stderr)
		}
	}
	if _, err := os.Stat(compiler.DefaultOutput); !os.IsNotExist(err) {
		t.Fatal("-explain wrote a file", err)
	}
	if err := os.WriteFile(compiler.DefaultOutput, []byte("package box\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := run(nil, io.Discard, &stderr); code != 1 || !strings.Contains(stderr.String(), "refusing to overwrite") {
		t.Fatalf("status %d: %s", code, &stderr)
	}
}
