package modeltest

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

//go:embed testdata/gocorpus/compare_test.go
var goCorpusDriver []byte

// Use the toolchain that runs the temporary modules. A relocated or
// trimmed test binary may not know where its sources are installed.
func corpusRoot(t *testing.T) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "env", "GOROOT")
	cmd.Env = moduleEnv(cmd)
	root, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	path := strings.TrimSpace(string(root))
	if !filepath.IsAbs(path) {
		t.Fatalf("invalid go env GOROOT: %q", path)
	}
	return path
}

// TestGoCorpus runs a few Go regression programs on every build. Set
// SCHEDTEST_GO_TEST to scan a trusted Go checkout's test tree or a subtree.
func TestGoCorpus(t *testing.T) {
	t.Parallel()
	root := os.Getenv("SCHEDTEST_GO_TEST")
	scan := root != ""
	if !scan {
		root = filepath.Join(corpusRoot(t), "test")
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

type corpusRow struct{ Package, Declaration, Outcome, Diagnostic string }

// Native Go runs before the driver is installed. Keep the identity of
// each native test through the compiled build, even when two packages
// use the same test name.
func compareGoCorpus(t *testing.T, dir, pattern string, native map[corpusTest]string, scan bool) {
	t.Helper()
	compiled := runGoCorpus(t, dir, pattern, len(native), scan, os.Getenv("SCHEDTEST_CORPUS_GUARD"))
	for test := range compiled {
		name := strings.TrimPrefix(test.name, "TestModel_")
		if test.name == "TestProgram" {
			name = "TestNative"
		}
		if native[corpusTest{test.pkg, name}] != "pass" {
			t.Fatalf("missing native pass for %s/%s", test.pkg, name)
		}
	}
	if os.Getenv("SCHEDTEST_CORPUS_REPORT") == "" {
		return
	}
	var rows []corpusRow
	for test, outcome := range compiled {
		var diagnostic string
		if outcome == "skip" {
			outcome, diagnostic = corpusSkip(t, dir, test)
		}
		rows = append(rows, corpusRow{test.pkg, test.name, outcome, diagnostic})
	}
	if err := reports.save(os.Getenv("SCHEDTEST_CORPUS_REPORT"), t.Name(), rows); err != nil {
		t.Fatal(err)
	}
}

// The corpus suites run in parallel and share one report path. Replace
// the rows of a repeated suite without losing rows from the other suites.
type corpusReports struct {
	mu     sync.Mutex
	suites map[string][]corpusRow
}

var reports corpusReports

func (r *corpusReports) save(path, suite string, rows []corpusRow) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.suites == nil {
		r.suites = make(map[string][]corpusRow)
	}
	slices.SortFunc(rows, func(a, b corpusRow) int {
		return cmp.Or(strings.Compare(a.Package, b.Package), strings.Compare(a.Declaration, b.Declaration))
	})
	r.suites[suite] = rows
	var all []corpusRow
	for _, name := range slices.Sorted(maps.Keys(r.suites)) {
		all = append(all, r.suites[name]...)
	}
	data, err := json.Marshal(all)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func TestCorpusReports(t *testing.T) {
	var r corpusReports
	path := filepath.Join(t.TempDir(), "results.json")
	if err := r.save(path, "stdlib", []corpusRow{{Package: "old"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.save(path, "go", []corpusRow{{Package: "types"}}); err != nil {
		t.Fatal(err)
	}
	if err := r.save(path, "stdlib", []corpusRow{
		{Package: "sort", Declaration: "TestA"},
		{Package: "cmp", Declaration: "TestZ"},
		{Package: "cmp", Declaration: "TestA"},
	}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []corpusRow{
		{Package: "types"},
		{Package: "cmp", Declaration: "TestA"},
		{Package: "cmp", Declaration: "TestZ"},
		{Package: "sort", Declaration: "TestA"},
	}
	var rows []corpusRow
	if err := json.Unmarshal(data, &rows); err != nil || !slices.Equal(rows, want) {
		t.Fatalf("combined report %s: %v", data, err)
	}
}

func corpusSkip(t *testing.T, dir string, test corpusTest) (string, string) {
	t.Helper()
	name := filepath.Join(dir, strings.TrimPrefix(test.pkg, "gocorpus/"), ".skip-"+test.name)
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

func recordCorpusResult(results map[corpusTest]string, key corpusTest, action string) error {
	if key.name == "" || action != "pass" && action != "skip" {
		return nil
	}
	if strings.Contains(key.name, "/") {
		// A parent can pass even if all its subtests skipped. Only
		// top-level compiled tests can carry a model skip record.
		if action == "skip" {
			return fmt.Errorf("skipped corpus subtest %s/%s", key.pkg, key.name)
		}
		return nil
	}
	if _, dup := results[key]; dup {
		return fmt.Errorf("duplicate corpus result for %s/%s", key.pkg, key.name)
	}
	results[key] = action
	return nil
}

func TestCorpusSubtestResults(t *testing.T) {
	for _, name := range []string{"TestParent/child", "TestParent/group/child"} {
		results := map[corpusTest]string{}
		child := corpusTest{"p", name}
		if err := recordCorpusResult(results, child, "pass"); err != nil || len(results) != 0 {
			t.Fatal(results, err)
		}
		if err := recordCorpusResult(results, child, "skip"); err == nil {
			t.Errorf("accepted skipped %s", name)
		}
		if err := recordCorpusResult(results, corpusTest{"p", "TestParent"}, "pass"); err != nil || len(results) != 1 {
			t.Fatal(results, err)
		}
	}
}

func runGoCorpus(t *testing.T, dir, pattern string, total int, allowSkip bool, guard string) map[corpusTest]string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "test", "-json", "-run", pattern, "-mod=mod", "-vet=off", "-count=1", "-timeout=5m", "./...")
	cmd.Dir = dir
	cmd.Env = moduleEnv(cmd, "GOFLAGS=-vet=off")
	label := pattern
	if guard != "" {
		// Only the compiled run gets the traps. Generated modules live in a
		// temporary directory and have no reusable persistent cache entries.
		cmd.Env = append(cmd.Env, "GOFLAGS=-vet=off \"-overlay="+guard+"\"")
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
		if err := recordCorpusResult(results, corpusTest{event.Package, event.Test}, event.Action); err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range results {
		if action == "pass" {
			passed++
		} else {
			skipped++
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
