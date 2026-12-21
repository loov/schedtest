package contract

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"
)

// sources type-checks the standard library once for all tests.
var sources = importer.ForCompiler(token.NewFileSet(), "source", nil)

// rewrite returns the code of one file with its contracts as Go code, and
// checks that the result compiles and keeps every line where it was.
func rewrite(t *testing.T, version, code string) (string, error) {
	t.Helper()
	check := func(src string, info *types.Info) (*token.FileSet, *ast.File, *types.Package) {
		t.Helper()
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, "p.go", src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("%v\n%s", err, src)
		}
		cfg := types.Config{Importer: sources, GoVersion: version}
		pkg, err := cfg.Check("p", fs, []*ast.File{file}, info)
		if err != nil {
			t.Fatalf("%v\n%s", err, src)
		}
		return fs, file, pkg
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Scopes: map[ast.Node]*types.Scope{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	fs, file, pkg := check(code, info)
	out, err := New(fs, pkg, info, []*ast.File{file}).Rewrite(file, []byte(code))
	if err != nil {
		return "", err
	}
	check(string(out), nil)
	return string(out), nil
}

// decls are the declarations that the code of the table tests uses.
const decls = `package p

import "sync"

type queue struct {
	mu, other sync.Mutex
	rw        sync.RWMutex
	cond      *sync.Cond
	next      *queue
	n         int
}

func use(f func()) {}

`

// TestOldPlace checks the line where the rewrite saves an old value. The
// comment "saved" marks it, and want is part of the error for code where the
// place depends on more than the code tells.
func TestOldPlace(t *testing.T) {
	for _, tt := range oldPlaces {
		t.Run(tt.name, func(t *testing.T) {
			code := decls + tt.code
			out, err := rewrite(t, "", code)
			if tt.want != "" {
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("want %q, got %v\n%s", tt.want, err, out)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := lineOf(code, "// saved")
			if got := lineOf(out, "schedtest_old1"); got != want {
				t.Errorf("saved on line %d, want %d\n%s", got, want, out)
			}
		})
	}
}

// TestRewriteErrors checks code that the rewrite rejects, and where.
func TestRewriteErrors(t *testing.T) {
	for _, tt := range []struct{ name, code, want string }{
		{"assert between parameters", "func f() {\n_ = func(\n//schedtest:assert true\nx int) {}\n}\n", "p.go:17:1: schedtest:assert must be a statement of its own"},
		{"assert between results", "func f() {\n_ = func() (\n//schedtest:assert true\nx int) { return 1 }\n}\n", "p.go:17:1: schedtest:assert must be a statement of its own"},
		{"assert in a type", "func f() {\nvar _ interface {\n//schedtest:assert true\nM()\n}\n}\n", "p.go:17:1: schedtest:assert must be a statement of its own"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if out, err := rewrite(t, "", decls+tt.code); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v\n%s", tt.want, err, out)
			}
		})
	}
}

// lineOf returns the number of the first line of text that contains part.
func lineOf(text, part string) int {
	before, _, ok := strings.Cut(text, part)
	if !ok {
		return -1
	}
	return strings.Count(before, "\n") + 1
}

// oldPlaces are the cases of TestOldPlace.
var oldPlaces = []struct{ name, code, want string }{
	{name: "entry", code: `
func f(q *queue) { // saved
	q.n++
	//schedtest:assert q.n == old(q.n)+1
}`},
	{name: "lock", code: `
func f(q *queue) {
	q.n++
	q.mu.Lock() // saved
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.mu.Unlock()
}`},
	{name: "released", code: `
func f(q *queue) { // saved
	q.mu.Lock()
	q.n++
	q.mu.Unlock()
	//schedtest:assert q.n == old(q.n)+1
}`},
	{name: "second lock", code: `
func f(q *queue) {
	q.mu.Lock()
	q.other.Lock() // saved
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.other.Unlock()
	q.mu.Unlock()
}`},
	{name: "second lock released", code: `
func f(q *queue) {
	q.mu.Lock() // saved
	q.other.Lock()
	q.other.Unlock()
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.mu.Unlock()
}`},
	{name: "wait", code: `
func f(q *queue) {
	q.mu.Lock()
	for q.n == 0 {
		q.cond.Wait()
	} // saved
	q.n--
	//schedtest:assert q.n == old(q.n)-1
	q.mu.Unlock()
}`},
	{name: "deferred", code: `
func f(q *queue) {
	q.mu.Lock() // saved
	defer q.mu.Unlock()
	q.n++
	//schedtest:assert q.n == old(q.n)+1
}`},
	{name: "one path", want: "is not held on every path", code: `
func f(q *queue) {
	if q.n > 0 {
		q.mu.Lock()
	}
	//schedtest:assert old(q.n) == q.n
}`},
}
