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
	dir, write := goCorpusModule(t)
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
	native := runGoCorpus(t, dir, "^TestNative$", len(drivers), false, "")
	driver := fmt.Appendf(bytes.Clone(goCorpusDriver), `
func TestProgram(t *testing.T) {
	compareProgram(t, %t, func(s *schedtest.Scenario) {
		s.Go("main", func(*schedtest.Actor) { main() })
	})
}
`, scan)
	for _, path := range drivers {
		write(path, driver)
	}
	compareGoCorpus(t, dir, "^TestProgram$", native, scan)
}

func goCorpusModule(t *testing.T) (dir string, write func(string, []byte)) {
	t.Helper()
	dir = t.TempDir()
	write = func(name string, data []byte) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0700); err != nil {
			t.Fatal(err)
		}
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

	return dir, write
}

type corpusTest struct{ pkg, name string }

// Native Go runs before the driver is installed. Keep the identity of
// each native test through both model builds, even when two packages
// use the same test name.
func compareGoCorpus(t *testing.T, dir, pattern string, native map[corpusTest]string, scan bool) {
	t.Helper()
	reference := runGoCorpus(t, dir, pattern, len(native), scan, "")
	for test := range reference {
		name := strings.TrimPrefix(test.name, "TestModel_")
		if test.name == "TestProgram" {
			name = "TestNative"
		}
		if native[corpusTest{test.pkg, name}] != "pass" {
			t.Fatalf("missing native pass for %s/%s", test.pkg, name)
		}
	}
	guard := os.Getenv("SCHEDTEST_CORPUS_GUARD")
	if guard == "" {
		return
	}
	compiled := runGoCorpus(t, dir, pattern, len(native), scan, guard)
	type row struct{ Package, Declaration, Outcome, Diagnostic string }
	var rows []row
	for test, want := range reference {
		if got := compiled[test]; got != want {
			t.Errorf("%s/%s: reference %s, compiled %q", test.pkg, test.name, want, got)
			continue
		}
		var diagnostic string
		if want == "skip" {
			kind, _ := corpusSkip(t, dir, test, "0")
			got, message := corpusSkip(t, dir, test, "1")
			if kind != got {
				t.Errorf("%s/%s: reference %s, compiled %s", test.pkg, test.name, kind, got)
			}
			want, diagnostic = got, message
		}
		rows = append(rows, row{test.pkg, test.name, want, diagnostic})
	}
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("SCHEDTEST_CORPUS_REPORT"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func corpusSkip(t *testing.T, dir string, test corpusTest, phase string) (string, string) {
	t.Helper()
	name := filepath.Join(dir, strings.TrimPrefix(test.pkg, "gocorpus/"), ".skip-"+phase+"-"+test.name)
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	outcome, diagnostic, ok := strings.Cut(string(data), "\n")
	if !ok || (outcome != "model-limit" && outcome != "rejected") {
		t.Fatalf("invalid skip record in %s", name)
	}
	return outcome, strings.ReplaceAll(diagnostic, dir, "gocorpus")
}

func runGoCorpus(t *testing.T, dir, pattern string, total int, allowSkip bool, guard string) map[corpusTest]string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-run", pattern, "-mod=mod", "-vet=off", "-count=1", "-timeout=5m", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "SCHEDTEST_CORPUS_COMPILED=0")
	label := pattern
	if guard != "" {
		// Only the compiled run gets the traps. Generated modules live in a
		// temporary directory and have no reusable persistent cache entries.
		cmd.Env = append(cmd.Env, "SCHEDTEST_CORPUS_COMPILED=1", "SCHEDTEST_SSA_CACHE=off", "GOFLAGS=-vet=off \"-overlay="+guard+"\"")
		label += " compiled"
	}
	results := map[corpusTest]string{}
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
		if event.Test != "" && !strings.Contains(event.Test, "/") {
			key := corpusTest{event.Package, event.Test}
			if event.Action == "pass" || event.Action == "skip" {
				if _, dup := results[key]; dup {
					t.Fatalf("duplicate corpus result for %s/%s", key.pkg, key.name)
				}
				results[key] = event.Action
			}
			switch event.Action {
			case "pass":
				passed++
			case "skip":
				skipped++
			}
		}
	}
	t.Logf("%s: %d programs, %d passed, %d skipped, %d failed or inconclusive", label, total, passed, skipped, total-passed-skipped)
	if runErr != nil {
		t.Fatalf("%v\n%s", runErr, stderr.Bytes())
	}
	if passed == 0 || passed+skipped != total || !allowSkip && skipped != 0 {
		t.Fatal("incomplete Go corpus comparison")
	}
	return results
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
