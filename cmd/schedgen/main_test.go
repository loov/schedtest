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
	if code := run([]string{"-explain"}, brokenWriter{}, io.Discard); code != 1 {
		t.Errorf("explanation write failure returned %d", code)
	}
	if _, err := os.Stat(compiler.DefaultOutput); !os.IsNotExist(err) {
		t.Fatal("-explain wrote a file", err)
	}
	t.Run("overlay only input", func(t *testing.T) {
		if err := os.WriteFile("source", []byte("package box\ntype Item struct{ Count int }\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("overlay.json", fmt.Appendf(nil, "{\"Replace\":{%q:%q}}", filepath.Join(dir, "only.go"), filepath.Join(dir, "source")), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOFLAGS", "-mod=mod -overlay="+filepath.Join(dir, "overlay.json"))
		var stderr bytes.Buffer
		if code := run([]string{"-state=Item", "-in=only.go"}, io.Discard, &stderr); code != 0 {
			t.Fatal(code, &stderr)
		}
		if data, err := os.ReadFile(compiler.DefaultOutput); err != nil || !bytes.Contains(data, []byte("Item")) {
			t.Fatal(string(data), err)
		}
	})
	if err := os.WriteFile(compiler.DefaultOutput, []byte("package box\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	if code := run(nil, io.Discard, &stderr); code != 1 || !strings.Contains(stderr.String(), "refusing to overwrite") {
		t.Fatalf("status %d: %s", code, &stderr)
	}
}

// TestCheck checks that -check accepts only the output that schedgen would
// write now, names the file otherwise and never writes.
func TestCheck(t *testing.T) {
	t.Setenv("GOFLAGS", "-mod=mod")
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	const source = "package box\nimport \"sync\"\ntype Box struct{ mu sync.Mutex; n int }\nfunc (b *Box) Put(){ b.mu.Lock(); b.n++; b.mu.Unlock() }\n"
	write("go.mod", fmt.Sprintf("module example.test/box\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root))
	write("box.go", source)
	write("box_sched_test.go", "package box\n//schedtest:scenario Fill Box.Put*2\n")
	for _, flags := range [][]string{
		nil,
		{"-out=plans_test.go"},
		{"-out=state_test.go", "-state=Box", "-omit=mu"},
		{"-out=native_test.go", "-native=Box"},
		{"-out=file_test.go", "-in=box.go", "-state=Box", "-omit=mu", "-tests=false"},
	} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			out := compiler.DefaultOutput
			if flags != nil {
				out = strings.TrimPrefix(flags[0], "-out=")
			}
			defer os.Remove(out)
			defer write("box.go", source)
			check := func(want string) {
				t.Helper()
				before, _ := os.ReadFile(out)
				var stderr bytes.Buffer
				code := run(append([]string{"-check"}, flags...), io.Discard, &stderr)
				if want == "" && code != 0 || want != "" && (code != 1 || !strings.Contains(stderr.String(), out) || !strings.Contains(stderr.String(), want)) {
					t.Errorf("status %d, want %q in: %s", code, want, &stderr)
				}
				after, err := os.ReadFile(out)
				if !bytes.Equal(before, after) || err != nil && !os.IsNotExist(err) {
					t.Error("changed the output", err)
				}
			}
			check("missing")
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatal("wrote a missing output", err)
			}
			if code := run(flags, io.Discard, io.Discard); code != 0 {
				t.Fatal(code)
			}
			check("")
			current := read(out)
			// The file records the flags, so -check does without them.
			var stderr bytes.Buffer
			for _, in := range []string{"", "."} {
				args := []string{"-check", "-out=" + out}
				if in != "" {
					args = append(args, "-in="+in)
				}
				if code := run(args, io.Discard, &stderr); code != 0 {
					t.Errorf("%q: status %d: %s", args, code, &stderr)
				}
			}
			if code := run([]string{"-check", "-out=" + out, "-state=Box", "-omit=mu,n"}, io.Discard, &stderr); code != 1 || !strings.Contains(stderr.String(), "out of date") {
				t.Errorf("with other flags: status %d: %s", code, &stderr)
			}
			// Earlier versions did not record them.
			if first, rest, _ := strings.Cut(current, "\n"); strings.HasPrefix(rest, "//schedgen:flags ") {
				_, rest, _ = strings.Cut(rest, "\n")
				write(out, first+"\n"+rest)
				check("")
			} else if len(flags) > 1 {
				t.Errorf("the output does not record %q", flags)
			}
			write(out, strings.ReplaceAll(current, "\n", "\r\n"))
			check("")
			write(out, current+"\n// edited\n")
			check("out of date")
			write(out, "package box\n")
			check("not generated by schedgen")
			write(out, current)
			// The new field changes the plan and the encoder, and the new
			// method changes the wrappers.
			write("box.go", strings.Replace(source, "n int }", "n, m int }", 1)+"func (b *Box) Take(){ b.mu.Lock(); b.m--; b.mu.Unlock() }\n")
			check("out of date")
			write("box.go", "package box\n")
			check("cannot check")
		})
	}
	var stderr bytes.Buffer
	if code := run([]string{"-check", "-explain"}, io.Discard, &stderr); code != 2 || !strings.Contains(stderr.String(), "-check") {
		t.Errorf("status %d: %s", code, &stderr)
	}
}

// TestInstalledBuildSettings runs a schedgen binary that was built with its
// own tag. The tag must not select files of the package it reads, while a
// tag from GOFLAGS must.
func TestInstalledBuildSettings(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "schedgen.exe")
	if out, err := exec.Command("go", "build", "-tags=tool", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	const put = "package box\nfunc (b *Box) Put(){ b.mu.Lock(); b.n%s; b.mu.Unlock() }\n"
	for name, data := range map[string]string{
		"go.mod":            fmt.Sprintf("module example.test/box\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", root),
		"box.go":            "package box\nimport \"sync\"\ntype Box struct{ mu sync.Mutex; n int }\n",
		"tool.go":           "//go:build tool\n\n" + fmt.Sprintf(put, "--"),
		"plain.go":          "//go:build !tool\n\n" + fmt.Sprintf(put, "++"),
		"box_sched_test.go": "package box\n//schedtest:scenario Fill Box.Put*2\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for flags, want := range map[string]string{"-mod=mod": "w.n++", "-mod=mod -tags=tool": "w.n--"} {
		cmd := exec.Command(bin)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOFLAGS="+flags)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		code, err := os.ReadFile(filepath.Join(dir, compiler.DefaultOutput))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(code, []byte(want)) {
			t.Errorf("GOFLAGS=%s: output lacks %s", flags, want)
		}
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
