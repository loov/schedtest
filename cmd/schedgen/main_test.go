package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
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
