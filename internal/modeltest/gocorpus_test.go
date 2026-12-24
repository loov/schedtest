package modeltest

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

//go:embed testdata/gocorpus/compare_test.go
var goCorpusDriver []byte

// TestGoCorpus runs a few Go regression programs on every build. Set
// SCHEDTEST_GO_TEST to scan a trusted Go checkout's test tree or a subtree.
func TestGoCorpus(t *testing.T) {
	t.Parallel()
	root := os.Getenv("SCHEDTEST_GO_TEST")
	scan := root != ""
	if !scan {
		root = filepath.Join(runtime.GOROOT(), "test")
		if _, err := os.Stat(root); os.IsNotExist(err) {
			t.Skip("Go installation omits the test tree")
		}
	}
	dir := t.TempDir()
	write := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile("../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	// Go's tests can use newer language features than schedtest itself.
	tags := build.Default.ReleaseTags
	lang := strings.TrimPrefix(tags[len(tags)-1], "go")
	mod := fmt.Sprintf("module gocorpus\n\ngo %s\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => %q\n", lang, repo)
	write("go.mod", []byte(mod))
	write("go.sum", sums)

	tree := os.DirFS(root)
	var drivers []string
	add := func(name string) {
		src, err := fs.ReadFile(tree, name)
		if err != nil {
			t.Fatal(err)
		}
		if !standaloneGoTest(t, tree, name, src) {
			if !scan {
				t.Fatalf("%s is no longer a standalone regression program", name)
			}
			return
		}
		if err := os.MkdirAll(filepath.Join(dir, name), 0700); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(name, "program.go"), src)
		path := filepath.Join(name, "compare_test.go")
		drivers = append(drivers, path)
		write(path, []byte(`package main
import "testing"
func TestNative(t *testing.T) { main() }
`))
	}
	if scan {
		err := fs.WalkDir(tree, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && strings.HasSuffix(path, ".dir") {
				return fs.SkipDir
			}
			if d.Type().IsRegular() && strings.HasSuffix(path, ".go") {
				add(path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(drivers) == 0 {
			t.Fatal("no standalone Go regression programs in", root)
		}
	} else {
		add("closure2.go")
		add("defernil.go")
		add("fixedbugs/bug236.go")     // package initialization and rune conversion
		add("fixedbugs/bug401.go")     // complex method results
		add("fixedbugs/bug406.go")     // discarded interface conversion
		add("fixedbugs/issue7550.go")  // zero-size slice overflow
		add("fixedbugs/issue8047.go")  // stack growth
		add("fixedbugs/issue9691.go")  // string range and byte conversion
		add("fixedbugs/issue23734.go") // unhashable interface keys
		add("fixedbugs/issue66585.go")
		add("fixedbugs/issue29013a.go")
		add("fixedbugs/issue72844.go")
		add("chan/sendstmt.go")
		add("interface/noeq.go")
		add("typeparam/append.go")
	}

	// Run Go in a separate process. A native call to main in the modeled
	// test package could mutate globals before the scenario starts.
	command := func(test string) *exec.Cmd {
		cmd := exec.CommandContext(t.Context(), "go", "test", "-run", "^"+test+"$", "-mod=mod", "-vet=off", "-count=1", "-timeout=30s", "./...")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off")
		return cmd
	}
	if out, err := command("TestNative").CombinedOutput(); err != nil {
		t.Fatalf("native Go: %v\n%s", err, out)
	}
	for _, path := range drivers {
		write(path, goCorpusDriver)
	}
	total := len(drivers)
	cmd := command("TestProgram")
	cmd.Args = append(cmd.Args, "-json")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, runErr := cmd.Output()
	var passed, skipped int
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var event struct{ Package, Action, Test, Output string }
		if err := dec.Decode(&event); err != nil {
			t.Fatal(err)
		}
		if event.Output != "" {
			t.Logf("%s: %s", event.Package, strings.TrimSpace(event.Output))
		}
		if event.Test == "TestProgram" {
			switch event.Action {
			case "pass":
				passed++
			case "skip":
				skipped++
			}
		}
	}
	t.Logf("%d programs, %d passed, %d skipped, %d failed or inconclusive", total, passed, skipped, total-passed-skipped)
	if runErr != nil {
		t.Fatalf("%v\n%s", runErr, stderr.Bytes())
	}
	if passed == 0 || passed+skipped != total {
		t.Fatal("incomplete Go corpus comparison")
	}
}

// Some // run tests check only that the program returns without panicking.
// The driver cannot check output or control goroutines started by main.
func standaloneGoTest(t *testing.T, tree fs.FS, name string, src []byte) bool {
	if !bytes.HasPrefix(src, []byte("// run\n")) {
		return false
	}
	if _, err := fs.Stat(tree, strings.TrimSuffix(name, ".go")+".out"); err == nil {
		return false
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	if f.Name.Name != "main" || len(f.Imports) != 0 {
		return false
	}
	for _, group := range f.Comments {
		for _, c := range group.List {
			if strings.HasPrefix(c.Text, "//go:") && c.Text != "//go:noinline" {
				return false
			}
		}
	}
	var main bool
	for n := range ast.Preorder(f) {
		switch x := n.(type) {
		case *ast.GoStmt:
			return false
		case *ast.FuncDecl:
			if x.Recv == nil {
				switch x.Name.Name {
				case "init":
					return false
				case "main":
					main = x.Body != nil && len(x.Body.List) != 0
				}
			}
		case *ast.CallExpr:
			if id, ok := ast.Unparen(x.Fun).(*ast.Ident); ok {
				if id.Name == "print" || id.Name == "println" {
					return false
				}
			}
		}
	}
	return main
}
