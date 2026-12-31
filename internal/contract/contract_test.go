package contract

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// sources type-checks the standard library once for all tests.
var sources = withForeign{importer.ForCompiler(token.NewFileSet(), "source", nil), map[string]*types.Package{}}

// rewrite returns the code of one file with its contracts as Go code, and
// checks that the result compiles. TestRetainedPositions checks locations.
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
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Scopes: map[ast.Node]*types.Scope{}, Selections: map[*ast.SelectorExpr]*types.Selection{}, Instances: map[*ast.Ident]types.Instance{}}
	fs, file, pkg := check(code, info)
	out, err := New(fs, pkg, info, []*ast.File{file}).Rewrite(file, []byte(code))
	if err != nil {
		return "", err
	}
	check(string(out), nil)
	return string(out), nil
}

// Directives insert checks before statements and inside one-line bodies.
// The remaining tokens must retain their adjusted positions in reports.
func TestRetainedPositions(t *testing.T) {
	const src = `package p
//schedtest:requires x > 0
//schedtest:ensures x > old(x)
func inc(x int) int { x++; return x }
//line input.go:90:3
func apply(x int) int {
    //schedtest:snapshot before = x
    x = inc(x)
    //schedtest:assert x > before
    return x
}
`
	out, err := rewrite(t, "", src)
	if err != nil {
		t.Fatal(err)
	}
	type point struct {
		file         string
		line, column int
		tok          token.Token
	}
	positions := func(s string) map[point]bool {
		var scan scanner.Scanner
		file := token.NewFileSet().AddFile("p.go", -1, len(s))
		scan.Init(file, []byte(s), nil, 0)
		seen := map[point]bool{}
		for {
			pos, tok, _ := scan.Scan()
			if tok == token.EOF {
				return seen
			}
			p := file.Position(pos)
			seen[point{p.Filename, p.Line, p.Column, tok}] = true
		}
	}
	got := positions(out)
	for p := range positions(src) {
		if !got[p] {
			t.Errorf("missing %s at %s:%d:%d", p.tok, p.file, p.line, p.column)
		}
	}
}

// decls are the declarations that the code of the table tests uses.
const decls = `package p

import (
	"sync"
	"time"
)

var _ time.Time

type queue struct {
	mu, other sync.Mutex
	rw        sync.RWMutex
	cond      *sync.Cond
	next      *queue
	n         int
}

func use(f func()) { f() }

`

func TestSimpleEnsures(t *testing.T) {
	pkg := types.NewPackage("p", "p")
	c := New(token.NewFileSet(), pkg, nil, nil)
	const src = "true"
	parsed, err := parser.ParseExpr(src)
	if err != nil {
		t.Fatal(err)
	}
	x, err := c.typed(parsed, src, 1, scope{Scope: pkg.Scope(), old: true})
	if err != nil {
		t.Fatal(err)
	}
	if x.checked != parsed {
		t.Fatal("reparsed an ensures with no calls to replace")
	}
}

// TestRewriteErrors checks code that the rewrite rejects, and where.
func TestRewriteErrors(t *testing.T) {
	for _, tt := range []struct{ name, code, want string }{
		{"blank lock", "type box struct{ _ sync.Mutex }\n//schedtest:lockorder queue.mu < box._\n", "p.go:21:1: schedtest:lockorder: box has no sync.Mutex or sync.RWMutex field _"},
		{"blank key", "type box struct{ mu sync.Mutex; _ string; _ int }\n//schedtest:lockorder box.mu by _\n", "p.go:21:1: schedtest:lockorder: box has no integer field _"},
		{"lockorder in literal", "var f = func() {\n//schedtest:lockorder queue.mu < queue.other\n}\n", "p.go:21:1: schedtest:lockorder belongs at package level"},
		{"assert after parenthesized panic", "func f() { (panic)(1)\n//schedtest:assert false\n}\n", "p.go:21:1: schedtest:assert never runs"},
		{"snapshot after parenthesized panic", "func f() { ((panic))(1)\n//schedtest:snapshot x = 1\n//schedtest:assert x > 0\n}\n", "p.go:21:1: schedtest:snapshot never runs"},
		{"assert in empty switch", "func f() { switch {\n//schedtest:assert true\n} }\n", "p.go:21:1: schedtest:assert must be a statement of its own"},
		{"assert in empty type switch", "func f(x any) { switch x.(type) {\n//schedtest:assert true\n} }\n", "p.go:21:1: schedtest:assert must be a statement of its own"},
		{"snapshot in empty select", "func f() { select {\n//schedtest:snapshot a = 1\n} }\n", "p.go:21:1: schedtest:snapshot must be a statement of its own"},
		{"assert between parameters", "func f() {\n_ = func(\n//schedtest:assert true\nx int) {}\n}\n", "p.go:22:1: schedtest:assert must be a statement of its own"},
		{"assert between results", "func f() {\n_ = func() (\n//schedtest:assert true\nx int) { return 1 }\n}\n", "p.go:22:1: schedtest:assert must be a statement of its own"},
		{"assert in a type", "func f() {\nvar _ interface {\n//schedtest:assert true\nM()\n}\n}\n", "p.go:22:1: schedtest:assert must be a statement of its own"},
		{"lock state of a value without an address", "func get() queue { return queue{} }\n\n//schedtest:requires !get().mu.Locked()\nfunc f() {}\n", "p.go:22:23: Locked reads the mutex in place, and get().mu has no address"},
		{"invariant on an interface", "//schedtest:invariant true\ntype I interface{ M() }\n", "p.go:20:1: an invariant cannot be on a pointer or interface type"},
		{"invariant on a pointer", "type T struct{}\n\n//schedtest:invariant true\ntype P *T\n", "p.go:22:1: an invariant cannot be on a pointer or interface type"},
		{"invariant on an alias of a pointer", "type T struct{ n int }\n\n//schedtest:invariant a.n >= 0\ntype A = *T\n", "p.go:22:1: an invariant cannot be on A, which stands for *T"},
		{"invariant on an alias of another package", "//schedtest:invariant true\ntype A = sync.Mutex\n", "p.go:20:1: an invariant cannot be on A, which stands for sync.Mutex"},
		{"invariants on a type and its alias", "//schedtest:invariant t.n >= 0\ntype T struct{ n int }\n\n//schedtest:invariant a.n >= 0\ntype A = T\n", "p.go:23:1: T and A are one type, which has invariants at p.go:21:6; put all of them there"},
		{"invariant on a blank type", "//schedtest:invariant true\ntype _ struct{ n int }\n", "p.go:20:1: an invariant cannot be on _, since no value has that type"},
		{"invariant on a local type", "func f() {\n//schedtest:invariant t.n >= 0\ntype T struct{ n int }\n_ = T{}\n}\n", "p.go:21:1: invariants of types declared inside a function are not supported"},
		{"invariant on a local type in a group", "func f() {\ntype (\n//schedtest:invariant t.n >= 0\nT struct{ n int }\n)\n_ = T{}\n}\n", "p.go:22:1: invariants of types declared inside a function are not supported"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if out, err := rewrite(t, "", decls+tt.code); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v\n%s", tt.want, err, out)
			}
		})
	}
}

func TestShadowedPanic(t *testing.T) {
	if _, err := rewrite(t, "", decls+"func f(panic func(int)) { (panic)(1)\n//schedtest:assert true\n}\n"); err != nil {
		t.Fatal(err)
	}
}

func TestRecursiveSlice(t *testing.T) {
	const code = `
type Tree[T any] []Tree[T]
type Alias = Tree[int]
func useTree(t Alias) {}
//schedtest:ensures true
func f() { useTree(Alias(nil)) }
`
	if _, err := rewrite(t, "", decls+code); err != nil {
		t.Fatal(err)
	}
}

func TestInvariantHeldText(t *testing.T) {
	const code = `//schedtest:invariant b.name != "schedtest_Held(" && b.name != "schedtest_RHeld("
type Box struct{ name string }
`
	if _, err := rewrite(t, "", decls+code); err != nil {
		t.Fatal(err)
	}
}

func TestContractShadow(t *testing.T) {
	for _, tt := range []struct{ name, code, shadow string }{
		{"requires", "//schedtest:requires false\nfunc f(schedtest_contractBegin func(bool) bool) {}\n", "schedtest_contractBegin"},
		{"assert in closure", "func f() { _ = func(schedtest_contract func(bool,string,bool,bool)) {\n//schedtest:assert false\n} }\n", "schedtest_contract"},
		{"deferred check", "//schedtest:ensures false\nfunc f(schedtest_ensures1 func(any)) {}\n", "schedtest_ensures1"},
		{"snapshot", "func f(schedtest_snapshotEnd func(int)) {\n//schedtest:snapshot x = 1\n//schedtest:assert x > 0\n}\n", "schedtest_snapshotEnd"},
		{"lock state", "//schedtest:requires q.mu.Held()\nfunc f(q *queue, schedtest_Held func(*sync.Mutex) bool) {}\n", "schedtest_Held"},
		{"lock state in closure", "//schedtest:requires func(schedtest_Held func(*sync.Mutex) bool) bool { return q.mu.Held() }(nil)\nfunc f(q *queue) {}\n", "schedtest_Held"},
		{"old in closure", "//schedtest:ensures func(schedtest_old1 int) bool { return old(x) == 1 }(1)\nfunc f(x int) {}\n", "schedtest_old1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := rewrite(t, "", decls+tt.code)
			if err == nil || !strings.Contains(err.Error(), "hides "+tt.shadow) {
				t.Fatalf("want shadow diagnostic for %s, got %v", tt.shadow, err)
			}
		})
	}
}

func TestUnrelatedContractNames(t *testing.T) {
	const code = `
func schedtest_snapshotEnd(n int) {}
func unrelated(schedtest_contract func()) { schedtest_contract() }
//schedtest:requires true
func f() { schedtest_snapshotEnd(1) }
`
	if _, err := rewrite(t, "", decls+code); err != nil {
		t.Fatal(err)
	}
}

// Shared assignments should not multiply the paths to one unlock.
func TestUnlockAliases(t *testing.T) {
	const src = `package p
type lock struct{}
func (*lock) Unlock() {}
func f(l *lock) {
	a := l.Unlock
	b := a
	b = a
	c := b
	c = b
	d := c
	d = c
	d()
}
`
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "p.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
	files := []*ast.File{file}
	pkg, err := new(types.Config).Check("p", fs, files, info)
	if err != nil {
		t.Fatal(err)
	}
	body := file.Decls[2].(*ast.FuncDecl).Body
	calls := 0
	f := newFuncs(New(fs, pkg, info, files), body)
	f.unlockCalls(body, func(*ast.SelectorExpr) { calls++ })
	if calls != 1 {
		t.Fatalf("visited the same unlock %d times, want once", calls)
	}
	fun := body.List[len(body.List)-1].(*ast.ExprStmt).X.(*ast.CallExpr).Fun
	targets := 0
	f.sources(fun, true, func(ast.Expr, int) { targets++ })
	if targets != 1 {
		t.Fatalf("visited the same target %d times, want once", targets)
	}
}

// TestEnsuresGuarded checks which ensures read a field that a lock guards
// after the function lets go of the lock.
func TestEnsuresGuarded(t *testing.T) {
	const (
		after = "and a lock guards it"
		types = `
type list struct {
	mu   sync.Mutex
	n    int
	free func()
}
type fact struct {
	mu   sync.Mutex
	name int
}
func (f *fact) ok() bool { return f.name > 0 }
type entry struct {
	mu     sync.Mutex
	cur    *fact
	all    []*fact
	byName map[int]*fact
	fixed  *fact
	pair   [2]*fact
	in     struct{ a, b int; to *fact }
	*fact
	key, val int
}
func (l *entry) change(m *fact) {
	l.cur, l.all, l.byName, l.fact, l.in.b = m, nil, nil, m, 1
	l.pair[0], l.in.to = m, m
	for l.key, l.val = range []int{1} {
	}
}
func (l *list) change() { l.n++ }
type stats[T ~int] struct{ n T }
func (s *stats[T]) inc(){ s.n++ }
func (s stats[T]) read() T { return s.n }
type meter struct{ mu sync.Mutex; stats[int]; extra stats[int]; ptr *stats[int] }
type spin struct{ held bool }
func (s *spin) Lock()   {}
func (s *spin) Unlock() {}
type byPointer struct {
	mu *sync.Mutex
	n  int
}
type byLocker struct {
	mu sync.Locker
	n  int
}
type bySpin struct {
	mu spin
	n  int
}
type onlyUnlock struct{ mu sync.Mutex }
func (o *onlyUnlock) Unlock() { o.mu.Unlock() }
type byOnlyUnlock struct {
	mu onlyUnlock
	n  int
}
type onlyLock struct{ mu sync.Mutex }
func (o *onlyLock) Lock() { o.mu.Lock() }
type byOnlyLock struct {
	mu onlyLock
	n  int
}
type onlyRUnlock struct{ mu sync.RWMutex }
func (o *onlyRUnlock) RUnlock() { o.mu.RUnlock() }
type byOnlyRUnlock struct {
	mu *onlyRUnlock
	n  int
}
type byUnlocker struct {
	mu interface{ Unlock() }
	n  int
}
type byEmbeddedOnly struct {
	*onlyUnlock
	n int
}
type door struct{ open int }
func (d *door) Unlock(key int) bool { d.open = key; return true }
type house struct {
	front door
	n     int
}
type embeds struct {
	sync.Mutex
	n int
}
type cursor struct {
	in *embeds
	n  int
}
type held struct {
	mu embeds
	n  int
}
type byEmbedded struct {
	*embeds
	at int
}
type bySpinPointer struct {
	mu *spin
	n  int
}
func (l *cursor) f()         { l.in.Lock(); l.n++; l.in.Unlock() }
func (l *held) change()      { l.n++ }
func (l *byEmbedded) change() { l.at++ }
func (l *bySpinPointer) change() { l.n++ }
func (l *byPointer) change() { l.n++ }
func (l *byLocker) change()  { l.n++ }
func (l *bySpin) change()    { l.n++ }
func (l *byOnlyUnlock) change()   { l.n++ }
func (l *byOnlyLock) change()     { l.n++ }
func (l *byOnlyRUnlock) change()  { l.n++ }
func (l *byUnlocker) change()     { l.n++ }
func (l *byEmbeddedOnly) change() { l.n++ }
func (l *house) change()          { l.n++ }
`
		node    = "type node struct{};func(n *node) ok()bool{return n!=nil};"
		embed   = "type box struct{mu sync.Mutex;*node}\n"
		replace = "\nfunc(x *box) f(){x.mu.Lock();x.node=&node{};x.mu.Unlock()}\n"
		nested  = "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();"
		unlock  = ";x.mu.Unlock()}\n"
		views   = "type box struct{mu *sync.Mutex; n,m int};type view struct{mu *sync.Mutex; n,m int}\n"
		whole   = "type box struct{mu *sync.Mutex; n int}\n//schedtest:ensures x.n>0\nfunc(x *box) f(){x.mu.Lock();"
		release = "() { l.mu.Lock(); l.mu.Unlock() }\n"
		keep    = "//schedtest:ensures l.n > 0\nfunc (l *list) f"
	)
	for _, tt := range []struct{ name, code, want string }{
		{"entry only", "//schedtest:ensures old(l.n)>0\nfunc(l *list) f(){l.mu.Unlock()}\n", ""},
		{"saved struct", "type box struct{mu sync.Mutex; stats struct{n int}}\n//schedtest:ensures old(x.stats).n==1\nfunc(x *box) f(){x.stats.n++;x.mu.Unlock()}\n", ""},
		{"saved array", "type box struct{mu sync.Mutex; a [1]struct{n int}}\n//schedtest:ensures (old(x.a))[0].n==1\nfunc(x *box) f(){x.a[0].n++;x.mu.Unlock()}\n", ""},
		{"live index", "type box struct{mu sync.Mutex; i int; a [1]struct{n int}}\n//schedtest:ensures old(x.a)[x.i].n==1\nfunc(x *box) f(){x.i=0;x.mu.Unlock()}\n", after},
		{"entry receiver", "type box struct{mu sync.Mutex; guard *sync.Mutex}\n//schedtest:ensures old(x.guard.Locked())\nfunc(x *box) f(){x.guard=nil;x.mu.Unlock()}\n", ""},
		{"entry and after", "//schedtest:ensures old(l.n)==l.n\nfunc(l *list) f(){l.mu.Unlock()}\n", after},
		{"array slice", "type box struct{mu sync.Mutex; a [2]int}\n//schedtest:ensures x.a[0]==0\nfunc(x *box) f(){x.a[:][0]=1;x.mu.Unlock()}\n", after},
		{"array slice alias", "type box struct{mu sync.Mutex; a [2]int}\n//schedtest:ensures x.a[0]==0\nfunc(x *box) f(){s:=x.a[:];s[0]++;x.mu.Unlock()}\n", after},
		{"slice append", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();_=append(x.a[:0],1);x.mu.Unlock()}\n", after},
		{"slice append spread", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();_=(append)(x.a[:0],[]int{1}...);x.mu.Unlock()}\n", after},
		{"slice append allocates", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();_=append(x.a[:0:0],1);x.mu.Unlock()}\n", ""},
		{"slice append no-op", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();_=append(x.a);x.mu.Unlock()}\n", ""},
		{"slice append shadow", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();append:=func(a []int,v int){};append(x.a,1);x.mu.Unlock()}\n", ""},
		{"slice copy no-op", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();copy(x.a[:0],[]int{1});x.mu.Unlock()}\n", ""},
		{"slice field", "type elem struct{n int};type box struct{mu sync.Mutex; a []elem}\n//schedtest:ensures x.a[0].n==1\nfunc(x *box) f(){x.mu.Lock();x.a[0].n++;x.mu.Unlock()}\n", after},
		{"generic slice field", "type box struct{mu sync.Mutex; a []stats[int]}\n//schedtest:ensures x.a[0].n==1\nfunc(x *box) f(){x.mu.Lock();x.a[0].n++;x.mu.Unlock()}\n", after},
		{"subslice field", "type box struct{mu sync.Mutex; a []stats[int]}\n//schedtest:ensures x.a[0].n==1\nfunc(x *box) f(){x.mu.Lock();x.a[:][0].n++;x.mu.Unlock()}\n", after},
		{"slice field address", "type box struct{mu sync.Mutex; a []stats[int]}\n//schedtest:ensures x.a[0].n==1\nfunc(x *box) f(){x.mu.Lock();p:=&x.a[0].n;*p=2;x.mu.Unlock()}\n", after},
		{"slice field method", "type box struct{mu sync.Mutex; a []stats[int]}\n//schedtest:ensures x.a[0].n==1\nfunc(x *box) f(){x.mu.Lock();x.a[0].inc();x.mu.Unlock()}\n", after},
		{"slice sibling", "type elem struct{n,m int};type box struct{mu sync.Mutex; a []elem}\n//schedtest:ensures x.a[0].m==1\nfunc(x *box) f(){x.mu.Lock();x.a[0].n++;x.mu.Unlock()}\n", ""},
		{"slice pointer", "type box struct{mu sync.Mutex; a []*stats[int]}\n//schedtest:ensures x.a[0].n==1\nfunc(x *box) f(){x.mu.Lock();x.a[0].n++;x.mu.Unlock()}\n", ""},
		{"empty copy literal", nested + "type row = []int; copy(x.a, row{})" + unlock, ""},
		{"empty append literal", nested + "_=append(x.a, []int{}...)" + unlock, ""},
		{"empty append slice", nested + "_=append(x.a, x.a[:0]...)" + unlock, ""},
		{"empty copy make", nested + "copy(x.a, make([]int,0,1))" + unlock, ""},
		{"empty append alias", nested + "p:=append(x.a, []int{}...); p[0]++" + unlock, after},
		{"nonempty append spread", nested + "_=append(x.a, []int{1}...)" + unlock, after},
		{"slice literal", nested + "s:=[][]int{x.a};s[0][0]++" + unlock, after},
		{"map literal", nested + "s:=map[int][]int{1:x.a};s[1][0]++" + unlock, after},
		{"array literal", nested + "s:=[1][]int{0:x.a};s[0][0]++" + unlock, after},
		{"nested literals", nested + "s:=[]map[int][]int{{1:x.a}};clear(s[0][1])" + unlock, after},
		{"appended reference", nested + "s:=append([][]int(nil),x.a);s[0][0]++" + unlock, after},
		{"append spread reference", nested + "s:=append([][]int(nil),[][]int{x.a}...);s[0][0]++" + unlock, after},
		{"append full slice", nested + "a:=make([][]int,1);s:=append(a[:0:0],x.a);s[0][0]++" + unlock, after},
		{"append keeps reference", nested + "a:=[][]int{x.a};s:=append(a[:1:1],nil);s[0][0]++" + unlock, after},
		{"append drops reference", nested + "a:=[][]int{x.a};s:=append(a[:0:0],[]int{1});s[0][0]++" + unlock, ""},
		{"append array elements", "type box struct{mu sync.Mutex; a [][1]int}\n//schedtest:ensures x.a[0][0]==1\nfunc(x *box) f(){x.mu.Lock();s:=append([][1]int(nil),x.a...);s[0][0]++" + unlock, ""},
		{"copy array references", nested + "rows:=[][1][]int{{x.a}};a:=make([][1][]int,1);copy(a,rows);a[0][0][0]++" + unlock, after},
		{"index array references", nested + "a:=make([][1][]int,1);a[0]=[1][]int{x.a};a[0][0][0]++" + unlock, after},
		{"append backing alias", nested + "a:=make([][]int,1);_=append(a[:0],x.a);a[0][0]++" + unlock, after},
		{"append replacing reference", nested + "s:=append([][]int(nil),x.a);s[0]=nil" + unlock, ""},
		{"append full backing", nested + "a:=[][]int{{1}};_=append(a[:0:0],x.a);a[0][0]++" + unlock, ""},
		{"append fresh copy", nested + "s:=append([]int(nil),x.a...);s[0]++" + unlock, ""},
		{"indexed reference", nested + "s:=make([][]int,1);s[0]=x.a;s[0][0]++" + unlock, after},
		{"indexed map alias", nested + "s:=map[int][]int{};a:=s;a[0]=x.a;s[0][0]++" + unlock, after},
		{"indexed reference loop", nested + "s:=make([][]int,1);for i:=range s{s[i]=x.a};for _,v:=range s{v[0]++}" + unlock, after},
		{"indexed closure", nested + "s:=make([][]int,1);p:=&s;func(){(*p)[0]=x.a}();s[0][0]++" + unlock, after},
		{"indexed generic", "func store[T any](s []T,v T){s[0]=v}\n" + nested + "s:=make([][]int,1);store(s,x.a);s[0][0]++" + unlock, after},
		{"indexed rebind", nested + "s:=make([][]int,1);s[0]=x.a;s[0]=nil" + unlock, ""},
		{"copied reference", nested + "s:=make([][]int,1);copy(s,[][]int{x.a});s[0][0]++" + unlock, after},
		{"copied alias", nested + "s:=make([][]int,1);a:=s;rows:=[][]int{x.a};(copy)(a,rows);s[0][0]++" + unlock, after},
		{"copied generic", "func store[T any](s []T,v T){copy(s,[]T{v})}\n" + nested + "s:=make([][]int,1);store(s,x.a);s[0][0]++" + unlock, after},
		{"copy empty", nested + "s:=[][]int{{1}};copy(s[:0],[][]int{x.a});s[0][0]++" + unlock, ""},
		{"copied rebind", nested + "s:=make([][]int,1);copy(s,[][]int{x.a});s[0]=nil" + unlock, ""},
		{"copy scalar elements", nested + "s:=make([]int,1);copy(s,x.a);s[0]++" + unlock, ""},
		{"literal helper", "func inc[T ~[]int](a []T){a[0][0]++}\n" + nested + "inc([][]int{x.a})" + unlock, after},
		{"literal closure", nested + "type rows = [][]int;s:=&rows{x.a};func(){(*s)[0][0]++}()" + unlock, after},
		{"literal range", nested + "for _,s:=range [][]int{x.a}{s[0]++}" + unlock, after},
		{"literal read", nested + "s:=[][]int{x.a};_=s[0][0]" + unlock, ""},
		{"literal rebind", nested + "s:=[][]int{x.a};s[0]=nil" + unlock, ""},
		{"literal array copy", "type box struct{mu sync.Mutex; a [1]int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=[][1]int{x.a};s[0][0]++" + unlock, ""},
		{"literal callback", keep + "(){l.mu.Lock();a:=[]func(){func(){}};s:=[][]func(){a};s[0][0]=l.mu.Unlock;a[0]()}\n", after},
		{"slice alias", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;s[0]++;x.mu.Unlock()}\n", after},
		{"map alias", "type box struct{mu sync.Mutex; a map[int]int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;s[0]++;x.mu.Unlock()}\n", after},
		{"map delete alias", "type box struct{mu sync.Mutex; a map[int]int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;delete(s,0);x.mu.Unlock()}\n", after},
		{"slice append alias", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a[:0];_=append(s,1);x.mu.Unlock()}\n", after},
		{"slice copy alias", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;copy(s,[]int{1});x.mu.Unlock()}\n", after},
		{"slice helper", "func inc[T ~[]int](s T){s[0]++};type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();inc(x.a);x.mu.Unlock()}\n", after},
		{"slice closure", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;func(){s[0]++}();x.mu.Unlock()}\n", after},
		{"slice loop", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;for range 2{s=s[:];s[0]++};x.mu.Unlock()}\n", after},
		{"slice alias field", "type box struct{mu sync.Mutex; a []stats[int]}\n//schedtest:ensures x.a[0].n==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;s[0].n++;x.mu.Unlock()}\n", after},
		{"slice alias sibling", "type elem struct{n,m int};type box struct{mu sync.Mutex; a []elem}\n//schedtest:ensures x.a[0].m==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;s[0].n++;x.mu.Unlock()}\n", ""},
		{"slice alias read only", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;_=s[0];x.mu.Unlock()}\n", ""},
		{"slice alias rebind", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;s=nil;_=s;x.mu.Unlock()}\n", ""},
		{"array copy", "type box struct{mu sync.Mutex; a [1]int}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();s:=x.a;s[0]++;x.mu.Unlock()}\n", ""},
		{"slice method", "type series []int;func(s series)inc(){s[0]++};type box struct{mu sync.Mutex; a series}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();x.a.inc();x.mu.Unlock()}\n", after},
		{"map method", "type series map[int]int;func(s series)inc(){s[0]++};type box struct{mu sync.Mutex; a series}\n//schedtest:ensures x.a[0]==1\nfunc(x *box) f(){x.mu.Lock();x.a.inc();x.mu.Unlock()}\n", after},
		{"slice copy", "type box struct{mu sync.Mutex; a []int}\n//schedtest:ensures x.a[0]==0\nfunc(x *box) f(){copy(x.a,[]int{1});x.mu.Unlock()}\n", after},
		{"map clear", "type box struct{mu sync.Mutex; a map[int]int}\n//schedtest:ensures len(x.a)==0\nfunc(x *box) f(){clear(x.a);x.mu.Unlock()}\n", after},
		{"map delete", "type box struct{mu sync.Mutex; a map[int]int}\n//schedtest:ensures len(x.a)==0\nfunc(x *box) f(){(delete)(x.a,0);x.mu.Unlock()}\n", after},
		{"shadow clear", "type box struct{mu sync.Mutex; a map[int]int}\n//schedtest:ensures len(x.a)==0\nfunc(x *box) f(){clear:=func(map[int]int){};clear(x.a);x.mu.Unlock()}\n", ""},
		{"pointer conversion", views + "//schedtest:ensures x.n>0\nfunc(x *box) f(){x.mu.Lock();(*view)(x).n++;x.mu.Unlock()}\n", after},
		{"pointer conversion alias", views + "type alias = view;func change(v *alias){v.n++}\n//schedtest:ensures x.n>0\nfunc(x *box) f(){x.mu.Lock();p:=(*alias)(x);func(){for range 2{change(p)}}();x.mu.Unlock()}\n", after},
		{"pointer conversion chain", views + "type next struct{mu *sync.Mutex; n,m int}\n//schedtest:ensures x.n>0\nfunc(x *box) f(){x.mu.Lock();(*next)((*view)(x)).n++;x.mu.Unlock()}\n", after},
		{"pointer conversion nested", "type box struct{mu sync.Mutex; s struct{n int}};type view struct{mu sync.Mutex; s struct{n int}}\n//schedtest:ensures x.s.n>0\nfunc(x *box) f(){x.mu.Lock();(*view)(x).s.n++;x.mu.Unlock()}\n", after},
		{"pointer conversion generic", "type box[T any] struct{mu sync.Mutex; n T};type view[T any] struct{mu sync.Mutex; n T}\n//schedtest:ensures x.n>0\nfunc f(x *box[int]){x.mu.Lock();(*view[int])(x).n++;x.mu.Unlock()}\n", after},
		{"pointer conversion read", views + "//schedtest:ensures (*view)(x).n>0\nfunc(x *box) f(){x.mu.Lock();x.n++;x.mu.Unlock()}\n", after},
		{"pointer conversion in separate contract", views + "//schedtest:ensures old((*view)(x).n)>0\nfunc(x *box) g(){x.mu.Unlock()}\n//schedtest:ensures x.n>0\nfunc(x *box) f(v *view){x.mu.Lock();v.n++;x.mu.Unlock()}\n", ""},
		{"pointer conversion slice", "type box struct{mu sync.Mutex; s []struct{n int}};type view struct{mu sync.Mutex; s []struct{n int}}\n//schedtest:ensures x.s[0].n>0\nfunc(x *box) f(){x.mu.Lock();(*view)(x).s[0].n++;x.mu.Unlock()}\n", after},
		{"recursive pointer conversion", "type chain[T any] []chain[T]\n//schedtest:ensures len(*(*chain[int])(x))>=0\nfunc f(x *chain[int],m *sync.Mutex){m.Unlock()}\n", ""},
		{"pointer conversion sibling", views + "//schedtest:ensures x.m>0\nfunc(x *box) f(){x.mu.Lock();(*view)(x).n++;x.mu.Unlock()}\n", ""},
		{"unrelated view", views + "//schedtest:ensures x.n>0\nfunc(x *box) f(v *view){x.mu.Lock();v.n++;x.mu.Unlock()}\n", ""},
		{"value conversion", views + "//schedtest:ensures x.n>0\nfunc(x *box) f(){x.mu.Lock();v:=view(*x);v.n++;x.mu.Unlock()}\n", ""},
		{"whole receiver", whole + "*x=box{x.mu,1};x.mu.Unlock()}\n", after},
		{"whole alias", whole + "p:=x;func(){for range 2{*p=box{x.mu,1}}}();x.mu.Unlock()}\n", after},
		{"whole helper", "func write[T any](p *T,v T){*p=v}\n" + whole + "write(x,box{x.mu,1});x.mu.Unlock()}\n", after},
		{"whole slice copy", whole + "ys:=[]box{{x.mu,0}};x=&ys[0];copy(ys,[]box{{x.mu,1}});x.mu.Unlock()}\n", after},
		{"whole slice copy zero", whole + "ys:=[]box{{x.mu,0}};copy(ys[:0],ys);x.mu.Unlock()}\n", ""},
		{"whole pointer parameter", "func assign[T any](p,v T){p=v}\n" + whole + "assign(x,x);x.mu.Unlock()}\n", ""},
		{"whole array", "type box struct{mu *sync.Mutex; n int}\nvar src,dst [1]box\n//schedtest:ensures dst[0].n>0\nfunc f(){dst=src;dst[0].mu.Unlock()}\n", after},
		{"whole range", whole + "for _,*x=range []box{{x.mu,1}}{};x.mu.Unlock()}\n", after},
		{"whole copy", whole + "other:=*x;_=other;x.mu.Unlock()}\n", ""},
		{"whole pointer", whole + "var p *box;p=x;_=p;x.mu.Unlock()}\n", ""},
		{"whole child", "type child struct{mu sync.Mutex; n int};type outer struct{mu sync.Mutex; c child}\n//schedtest:ensures x.c.n==0\nfunc(x *outer) f(){x.c=child{n:1};x.mu.Unlock()}\n", after},
		{"inner write", "type child struct{mu sync.Mutex; n int};type outer struct{mu sync.Mutex; c child}\n//schedtest:ensures x.c==x.c\nfunc(x *outer) f(){x.c.n++;x.mu.Unlock()}\n", after},
		{"embedded child", "type child struct{mu sync.Mutex; n int};type outer struct{mu sync.Mutex; child}\n//schedtest:ensures x.n==0\nfunc(x *outer) f(){x.child=child{n:1};x.mu.Unlock()}\n", after},
		{"inner sibling", "type child struct{mu sync.Mutex; n,m int};type outer struct{mu sync.Mutex; c child}\n//schedtest:ensures x.c.m==0\nfunc(x *outer) f(){x.c.n++;x.mu.Unlock()}\n", ""},
		{"asserted result", "func release(l *list) any {return l.mu.Unlock}\n" + keep + "(){defer release(l).(func())()}\n", after},
		{"array result", "func release(l *list) [1]func(){return [1]func(){l.mu.Unlock}}\n" + keep + "(){defer release(l)[0]()}\n", after},
		{"pointer result", "func release(l *list) *func(){f:=l.mu.Unlock;return &f}\n" + keep + "(){(*release(l))()}\n", after},
		{"pointer alias", "type action = func(); func release[T any](v T)*T{return &v}\n" + keep + "(){var f action=l.mu.Unlock; p:=release(f); defer (*p)()}\n", after},
		{"pointer closure", keep + "(){ f:=func()*func(){release:=func(){l.mu.Unlock()}; return &release}; (*f())()}\n", after},
		{"callback copy", keep + "(){a:=[]func(){func(){}}; copy(a, []func(){l.mu.Unlock});a[0]()}\n", after},
		{"callback copy alias", keep + "(){a:=[1]func(){func(){}};b:=a[:];(copy)(b,[]func(){l.mu.Unlock});a[0]()}\n", after},
		{"callback copy no-op", keep + "(){a:=[]func(){func(){}};copy(a[:0],[]func(){l.mu.Unlock});a[0]()}\n", ""},
		{"safe callback copy", keep + "(){a:=[]func(){func(){}};copy(a,[]func(){func(){}});a[0]()}\n", ""},
		{"callback append", keep + "(){a:=[]func(){func(){}};_=append(a[:0],l.mu.Unlock);a[0]()}\n", after},
		{"callback append ellipsis", keep + "(){a:=[]func(){func(){}};b:=a[:0];_=(append)(b,[]func(){l.mu.Unlock}...);a[0]()}\n", after},
		{"callback append allocates", keep + "(){a:=[]func(){func(){}};_=append(a[:0:0],l.mu.Unlock);a[0]()}\n", ""},
		{"callback append no-op", keep + "(){a:=[]func(){func(){}};b:=append(a);b[0]=l.mu.Unlock;a[0]()}\n", after},
		{"safe callback append", keep + "(){a:=[]func(){func(){}};_=append(a[:0],func(){});a[0]()}\n", ""},
		{"callback slice method write", "type actions []func();func(a actions)set(l *list){a[0]=l.mu.Unlock}\n" + keep + "(){a:=actions{func(){}};a.set(l);a[0]()}\n", after},
		{"callback pointer write", keep + "(){u:=func(){};p:=&u;*p=l.mu.Unlock;u()}\n", after},
		{"callback slice write", keep + "(){a:=[]func(){func(){}}; b:=a;b[0]=l.mu.Unlock;a[0]()}\n", after},
		{"callback map write", keep + "(){a:=map[int]func(){0:func(){}};b:=a;b[0]=l.mu.Unlock;a[0]()}\n", after},
		{"callback alias closure", keep + "(){a:=[1]func(){func(){}}; b:=a[:];func(){b[:][0]=l.mu.Unlock}();a[0]()}\n", after},
		{"callback alias loop", keep + "(){a:=[]func(){func(){}};b:=a;for range 2{b=b[:];b[0]=l.mu.Unlock};a[0]()}\n", after},
		{"callback alias helper", "func set(p *func(),l *list){*p=l.mu.Unlock}\n" + keep + "(){u:=func(){};set(&u,l);u()}\n", after},
		{"callback alias generic", "func set[S ~[]func()](a S,l *list){a[0]=l.mu.Unlock}\n" + keep + "(){a:=[]func(){func(){}};set(a,l);a[0]()}\n", after},
		{"callback closure returns alias", keep + "(){u:=func(){};get:=func()*func(){return &u};*get()=l.mu.Unlock;u()}\n", after},
		{"callback helper returns alias", "var u=func(){};func get()*func(){return &u}\n" + keep + "(){*get()=l.mu.Unlock;u()}\n", after},
		{"callback array copy", keep + "(){a:=[1]func(){func(){}}; b:=a;b[0]=l.mu.Unlock;a[0]()}\n", ""},
		{"callback slice rebound", keep + "(){a:=[]func(){func(){}}; b:=a;b=[]func(){l.mu.Unlock};_=b;a[0]()}\n", ""},
		{"callback write safe", keep + "(){a:=[]func(){func(){}}; b:=a;b[0]=func(){};a[0]()}\n", ""},
		{"pointer argument", "func call(l *list){release:=l.mu.Unlock; l.f(&release)}\n" + keep + "(p *func()){(*p)()}\n", after},
		{"unresolved pointer", keep + "(p *func()){(*p)()}\n", after},
		{"safe pointer", "func release() *func(){f:=func(){};return &f}\n" + keep + "(){(*release())()}\n", ""},
		{"unused pointer", "func release(l *list) *func(){f:=l.mu.Unlock;return &f}\n" + keep + "(){_ = *release(l)}\n", ""},
		{"received callback", keep + "(){ch:=make(chan func(),1); ch<-l.mu.Unlock; (<-ch)()}\n", after},
		{"received callback alias", keep + "(){ch:=make(chan func(),1); c:=ch; c<-l.mu.Unlock; release:=<-ch; defer release()}\n", after},
		{"received callback argument", "func send[T any](c chan<- T,v T){c<-v}\n" + keep + "(){ch:=make(chan func(),1); send(ch,l.mu.Unlock); (<-ch)()}\n", after},
		{"received callback closure", keep + "(){ch:=make(chan func(),1); go func(){ch<-l.mu.Unlock}(); (<-ch)()}\n", after},
		{"received callback pointer", keep + "(){ch:=make(chan func(),1); p:=&ch; *p<-l.mu.Unlock; (<-ch)()}\n", after},
		{"generic range skips callbacks", "//schedtest:ensures l.n>0\nfunc f[T ~[]func()](l *list){a:=T{l.mu.Unlock};for range a {l.n++}}\n", ""},
		{"generic range skips map values", "type values interface{~map[int]func()}\n//schedtest:ensures l.n>0\nfunc f[T values](l *list){for range (T{0:l.mu.Unlock}) {l.n++}}\n", ""},
		{"generic range calls element", "//schedtest:ensures l.n>0\nfunc f[T ~[]func()](l *list){a:=T{l.mu.Unlock};for _,u:=range a {u()}}\n", after},
		{"generic range calls iterator", "//schedtest:ensures l.n>0\nfunc f[T ~func(func()bool)](l *list){var it T=func(y func()bool){l.mu.Unlock()};for range it {}}\n", after},
		{"range skips callbacks", keep + "(){us:=[]func(){l.mu.Unlock};for range us {l.n++}}\n", ""},
		{"range calls element", keep + "(){us:=[1]func(){l.mu.Unlock};for _,u:=range us {u()}}\n", after},
		{"range calls iterator", keep + "(){it:=func(yield func()bool){l.mu.Unlock()};for range it {}}\n", after},
		{"range skips map callbacks", keep + "(){for range map[int]func(){0:l.mu.Unlock} {}}\n", ""},
		{"received callback range", keep + "(){ch:=make(chan func(),1); ch<-l.mu.Unlock; close(ch); for release:=range ch {release()}}\n", after},
		{"received callback unknown", keep + "(ch <-chan func()){(<-ch)()}\n", after},
		{"safe callback channel", keep + "(){ch:=make(chan func(),1); ch<-func(){}; (<-ch)()}\n", ""},
		{"unused callback channel", keep + "(){ch:=make(chan func(),1); ch<-l.mu.Unlock; _=<-ch}\n", ""},
		{"map result", "func release(l *list) map[int]func(){return map[int]func(){1:l.mu.Unlock}}\n" + keep + "(){defer release(l)[1]()}\n", after},
		{"unused container", "func release(l *list) any {return l.mu.Unlock}\n" + keep + "(){_ = release(l).(func())}\n", ""},
		{"parameter callback", "func invoke(l *list){l.f(l.mu.Unlock)}\n" + keep + "(release func()){defer release()}\n", after},
		{"unknown callback slice", keep + "(a []func()){a[0]()}\n", after},
		{"unknown callback array", keep + "(a [1]func()){defer a[0]()}\n", after},
		{"unknown callback map", keep + "(m map[int]func()){g:=m[0];g()}\n", after},
		{"unknown asserted callback", keep + "(x any){x.(func())()}\n", after},
		{"unused incoming callbacks", keep + "(a []func()){_=a[0]}\n", ""},
		{"known callback bucket", keep + "(){a:=[]any{func(){}}; a[0].(func())()}\n", ""},
		{"unresolved callback", keep + "(release func()){defer release()}\n", after},
		{"safe parameter", "func invoke(l *list){l.f(func(){})}\n" + keep + "(release func()){defer release()}\n", ""},
		{"constructor callback", "func setup(l *list){l.free=l.mu.Unlock}\n" + keep + "(){defer l.free()}\n", after},
		{"constructor callback alias", "func setup(l *list){u:=l.mu.Unlock; l.free=u}\n" + keep + "(){defer l.free()}\n", after},
		{"constructor safe", "func setup(l *list){l.free=func(){}}\n" + keep + "(){defer l.free()}\n", ""},
		{"release via interface", "func(l *list) Release(){l.mu.Unlock()}\n" + keep + "(){var r interface{Release()}=l;r.Release()}\n", after},
		{"release via constraint", "func(l *list) Release(){l.mu.Unlock()}\nfunc drop[T interface{Release()}](t T){t.Release()}\n" + keep + "(){drop(l)}\n", after},
		{"generic result", "func(l *list) Done() int{l.mu.Unlock();return 0};func release[T any](x interface{Done() T}){x.Done()}\n" + keep + "(){release[int](l)}\n", after},
		{"generic parameter", "func(l *list) Drop([]int){l.mu.Unlock()};type call[T any] interface{Drop([]T)};func release[T any](x call[T]){for range 1 {func(){x.Drop(nil)}()}}\n" + keep + "(){release[int](l)}\n", after},
		{"generic method value", "func(l *list) Drop(*int){l.mu.Unlock()};type call[T any] = interface{Drop(*T)};func release[T any](x call[T]){drop:=x.Drop;defer drop(nil)}\n" + keep + "(){release[int](l)}\n", after},
		{"generic nested type", "type item[T any] struct{v T};func(l *list) Drop(map[int]item[int]){l.mu.Unlock()};func release[T any](x interface{Drop(map[int]item[T])}){x.Drop(nil)}\n" + keep + "(){release[int](l)}\n", after},
		{"generic distinct calls", "type call[T any] interface{Drop(T)};type safe struct{};func(safe) Drop(string){};func(l *list) Drop(int){l.mu.Unlock()}\n" + keep + "(){var a call[string]=safe{};var b call[int]=l;a.Drop(\"\");b.Drop(1)}\n", after},
		{"generic distinct method values", "type call[T any] interface{Drop(T)};type safe struct{};func(safe) Drop(string){};func(l *list) Drop(int){l.mu.Unlock()}\n" + keep + "(){var a call[string]=safe{};var b call[int]=l;a.Drop(\"\");drop:=b.Drop;drop(1)}\n", after},
		{"generic instance safe", "type call[T any] interface{Drop(T)};type safe struct{};func(safe) Drop(string){};func(l *list) Drop(int){l.mu.Unlock()}\n" + keep + "(){var a call[string]=safe{};a.Drop(\"\");a.Drop(\"\")}\n", ""},
		{"generic different arity", "func(l *list) Drop(int){l.mu.Unlock()};type safe struct{};func(safe) Drop() int{return 0};func release[T any](x interface{Drop() T}){x.Drop()}\n" + keep + "(){release[int](safe{})}\n", ""},
		{"concrete different result", "func(l *list) Drop() string{l.mu.Unlock();return \"\"};type safe struct{};func(safe) Drop() int{return 0};func release(x interface{Drop() int}){x.Drop()}\n" + keep + "(){release(safe{})}\n", ""},
		{"generic receiver", "type dropper[T any] struct{l *list}; func(d dropper[T]) Drop(T){ d.l.mu.Unlock() }\n" + keep + "(){ var r interface{Drop(int)}=dropper[int]{l}; r.Drop(1) }\n", after},
		{"promoted generic method", "type dropper[T any] struct{l *list}; func(d *dropper[T]) Drop([]T){ d.l.mu.Unlock() }; type wrapper struct{dropper[int]}\n" + keep + "(){ var r interface{Drop([]int)}=&wrapper{dropper[int]{l}}; release:=r.Drop; defer release(nil) }\n", after},
		{"unrelated generic method", "type dropper[T any] struct{l *list}; func(d dropper[T]) Drop(T){ d.l.mu.Unlock() }; type other struct{};func(other) Drop(){}\n" + keep + "(){ var r interface{Drop()}=other{}; r.Drop() }\n", ""},
		{"unrelated implementation", "type other struct{};func(*other) Release(){};func(l *list) Release(int){l.mu.Unlock()}\n" + keep + "(){var r interface{Release()}=&other{};r.Release()}\n", ""},
		// Nothing assigns name, only the field that leads to it.
		{"mutable lock pointer", "type box struct{ mu sync.Mutex; guard *sync.Mutex }\n//schedtest:ensures !x.guard.Locked()\nfunc (x *box) f() { x.mu.Lock(); x.guard = &x.mu; x.mu.Unlock() }\n", "ensures reads x.guard after"},
		{"immutable lock pointer", "type box struct{ mu sync.Mutex; guard *sync.Mutex }\n//schedtest:ensures !x.guard.Locked()\nfunc (x *box) f() { x.mu.Lock(); x.mu.Unlock() }\n", ""},
		{"pointer method", "//schedtest:ensures x.extra.n > 0\nfunc (x *meter) f() { x.mu.Lock(); x.extra.inc(); x.mu.Unlock() }\n", after},
		{"pointer method value", "//schedtest:ensures x.extra.n > 0\nfunc (x *meter) f() { u := x.extra.inc; u(); x.mu.Unlock() }\n", after},
		{"promoted receiver", node + embed + "//schedtest:ensures x.ok()" + replace, after},
		{"called method expression", node + embed + "//schedtest:ensures (*box).ok(x)" + replace, after},
		{"unused method expression", node + embed + "//schedtest:ensures (*box).ok!=nil" + replace, ""},
		{"explicit receiver", node + embed + "//schedtest:ensures x.node.ok()" + replace, after},
		{"promoted receiver chain", node + "type mid struct{*node};type box struct{mu sync.Mutex;*mid}\n//schedtest:ensures x.ok()\nfunc(x *box) f(){x.mu.Lock();x.mid=&mid{};x.mu.Unlock()}\n", after},
		{"promoted receiver alias", node + "type alias = node;type box struct{mu sync.Mutex;*alias}\n//schedtest:ensures x.ok()\nfunc(x *box) f(){x.mu.Lock();x.alias=&node{};x.mu.Unlock()}\n", after},
		{"promoted receiver generic", "type node[T any] struct{};func(n *node[T]) ok()bool{return n!=nil};type box struct{mu sync.Mutex;*node[int]}\n//schedtest:ensures x.ok()\nfunc(x *box) f(){x.mu.Lock();x.node=&node[int]{};x.mu.Unlock()}\n", after},
		{"promoted value receiver", "type node struct{v bool};func(n node) ok()bool{return n.v};type box struct{mu sync.Mutex;node}\n//schedtest:ensures x.ok()\nfunc(x *box) f(){x.mu.Lock();x.v=true;x.mu.Unlock()}\n", after},
		{"promoted stable receiver", node + embed + "//schedtest:ensures x.ok()\nfunc(x *box) f(){x.mu.Lock();x.mu.Unlock()}\n", ""},
		{"shadowed receiver", node + embed + "func(x *box) ok()bool{return x!=nil}\n//schedtest:ensures x.ok()" + replace, ""},
		{"promoted entry receiver", node + embed + "//schedtest:ensures old(x.ok())" + replace, ""},
		{"promoted pointer method", "//schedtest:ensures x.n > 0\nfunc (x *meter) f() { x.inc(); x.mu.Unlock() }\n", after},
		{"method of pointer field", "//schedtest:ensures x.ptr != nil\nfunc (x *meter) f() { x.ptr.inc(); x.mu.Unlock() }\n", ""},
		{"value method", "//schedtest:ensures x.extra.n > 0\nfunc (x *meter) f() { x.extra.read(); x.mu.Unlock() }\n", ""},
		{"state after unlock", "//schedtest:ensures !x.mu.Locked()\nfunc (x *meter) f() { x.mu.Lock(); x.mu.Unlock() }\n", ""},
		{"pointer increment", "//schedtest:ensures x.n > 0\nfunc (x *queue) f() { x.mu.Lock(); p := &x.n; (*p)++; x.mu.Unlock() }\n", "ensures reads x.n after"},
		{"helper writes pointer", "func write[T any](p *T, v T){ *p=v }\n//schedtest:ensures x.n > 0\nfunc (x *queue) f() { x.mu.Lock(); write(&x.n,1); x.mu.Unlock() }\n", "ensures reads x.n after"},
		{"pointer to sibling", "//schedtest:ensures x.n > 0\nfunc (x *queue) f() { p:=&x.next; *p=nil; x.mu.Unlock() }\n", ""},
		{"pointer to a constant", "//schedtest:ensures l.cur.name > 0\nfunc (l *entry) f" + release, "ensures reads l.cur after"},
		{"slice to a constant", "//schedtest:ensures l.all[0].name > 0\nfunc (l *entry) f" + release, "ensures reads l.all after"},
		{"map to a constant", "//schedtest:ensures l.byName[1].name > 0\nfunc (l *entry) f" + release, "ensures reads l.byName after"},
		{"array to a constant", "//schedtest:ensures l.pair[0].name > 0\nfunc (l *entry) f" + release, "ensures reads l.pair after"},
		{"struct to a constant", "//schedtest:ensures l.in.to.name > 0\nfunc (l *entry) f" + release, "ensures reads l.in.to after"},
		{"method of a pointer", "//schedtest:ensures l.cur.ok()\nfunc (l *entry) f" + release, "ensures reads l.cur after"},
		{"dereference to a constant", "//schedtest:ensures (*l.cur).name > 0\nfunc (l *entry) f" + release, "ensures reads l.cur after"},
		{"embedded pointer to a constant", "//schedtest:ensures l.name > 0\nfunc (l *entry) f" + release, "ensures reads l.name after"},
		{"pointer that never changes", "//schedtest:ensures l.fixed.name > 0\nfunc (l *entry) f" + release, ""},
		{"key of a range", "//schedtest:ensures l.key > 0\nfunc (l *entry) f" + release, "ensures reads l.key after"},
		{"value of a range", "//schedtest:ensures l.val > 0\nfunc (l *entry) f" + release, "ensures reads l.val after"},
		{"pointer to a mutex", "//schedtest:ensures l.n > 0\nfunc (l *byPointer) f" + release, "ensures reads l.n after"},
		{"locker", "//schedtest:ensures l.n > 0\nfunc (l *byLocker) f" + release, "ensures reads l.n after"},
		{"mutex of the program", "//schedtest:ensures l.n > 0\nfunc (l *bySpin) f" + release, "ensures reads l.n after"},
		{"pointer to a mutex of the program", "//schedtest:ensures l.n > 0\nfunc (l *bySpinPointer) f" + release, "ensures reads l.n after"},
		{"type that only unlocks", "//schedtest:ensures l.n > 0\nfunc (l *byOnlyUnlock) f() { l.mu.mu.Lock(); l.mu.Unlock() }\n", "ensures reads l.n after"},
		{"type that only locks", "//schedtest:ensures l.n > 0\nfunc (l *byOnlyLock) f() { l.mu.Lock(); l.mu.mu.Unlock() }\n", "ensures reads l.n after"},
		{"type that only unlocks for reading", "//schedtest:ensures l.n > 0\nfunc (l *byOnlyRUnlock) f() { l.mu.mu.RLock(); defer l.mu.RUnlock() }\n", "ensures reads l.n after"},
		{"interface that only unlocks", "//schedtest:ensures l.n > 0\nfunc (l *byUnlocker) f() { l.mu.Unlock() }\n", "ensures reads l.n after"},
		{"embedded type that only unlocks", "//schedtest:ensures l.n > 0\nfunc (l *byEmbeddedOnly) f() { l.mu.Lock(); l.Unlock() }\n", "ensures reads l.n after"},
		{"method expression", "//schedtest:ensures l.n > 0\nfunc (l *byOnlyUnlock) f() { (*onlyUnlock).Unlock(&l.mu) }\n", "ensures reads l.n after"},
		{"type that only unlocks, left locked", "//schedtest:ensures l.n > 0\nfunc (l *byOnlyUnlock) f() { l.mu.mu.Lock() }\n", ""},
		{"unrelated method named Unlock", "//schedtest:ensures l.n > 0\nfunc (l *house) f() { l.front.Unlock(1) }\n", ""},
		{"struct with an embedded mutex", "//schedtest:ensures l.n > 0\nfunc (l *held) f" + release, "ensures reads l.n after"},
		{"embedded pointer to one", "//schedtest:ensures l.at > 0\nfunc (l *byEmbedded) f() { l.Lock(); l.Unlock() }\n", "ensures reads l.at after"},
		{"pointer to one", "//schedtest:ensures l.n > 0\nfunc (l *cursor) g() { l.in.Lock(); l.in.Unlock() }\n", ""},
		{"count behind a pointer to one", "//schedtest:ensures l.in.n > 0\nfunc (l *cursor) g() { l.in.Lock(); l.in.n++; l.in.Unlock() }\n", "ensures reads l.in.n after"},
		{"whole after repeated writes", "//schedtest:ensures l.in.a > 0\nfunc (l *entry) f() { l.in.b++; l.in.b++; var x entry; l.in = x.in; l.mu.Unlock() }\n", after},
		{"whole before nested write", "//schedtest:ensures l.in.a > 0\nfunc (l *entry) f() { var x entry; l.in = x.in; l.in.b++; l.mu.Unlock() }\n", after},
		{"whole read after nested write", "//schedtest:ensures l.in == l.in\nfunc (l *entry) f" + release, after},
		{"value next to a written one", "//schedtest:ensures l.in.a > 0\nfunc (l *entry) f" + release, ""},

		{"returned after direct call", keep + "() { g := func() func(){ return l.mu.Unlock }; g(); g()() }\n", after},
		{"unused return", keep + "() { g := func() func(){ return l.mu.Unlock }; g(); g() }\n", ""},
		{"helper stores callback", "func set(l *list) { l.free = l.mu.Unlock }\n" + keep + "() { l.free(); set(l); l.free() }\n", after},
		{"second ensures after helper", "//schedtest:ensures true\nfunc drop(l *list) { l.mu.Unlock() }\n//schedtest:ensures true\n" + keep + "() { drop(l) }\n", after},
		{"map key stays an integer", "func sink(int){}\n" + keep + "(){ k:=1; _=map[int]func(){k:l.mu.Unlock}; sink(k) }\n", ""},
		{"keyed callback", "type release struct{run func()}\n" + keep + "(){u:=release{run:l.mu.Unlock};u.run()}\n", after},
		{"positional callback", "type release struct{ run func() }\n" + keep + "() { u := release{l.mu.Unlock}; defer u.run() }\n", after},
		{"generic positional callback", "type pair[T any] struct{ x T; run func() }\n" + keep + "() { u := &pair[int]{0, l.mu.Unlock}; defer u.run() }\n", after},
		{"stored callback only", "type release struct{ run func() }\n" + keep + "() { _ = release{l.mu.Unlock} }\n", ""},
		{"inline callback", keep + "() { defer []func(){l.mu.Unlock}[0]() }\n", after},
		{"inline map callback", keep + "() { map[int]func(){1:l.mu.Unlock}[1]() }\n", after},
		{"deferred wait group", keep + "() { var wg sync.WaitGroup; defer wg.Go(func() { l.mu.Unlock() }) }\n", ""},
		{"deferred timer", keep + "() { defer time.AfterFunc(0, l.mu.Unlock) }\n", ""},
		{"returned unlock", "func (l *list) release() func(){ return l.mu.Unlock }\n" + keep + "() { defer l.release()() }\n", after},
		{"nested result", keep + "(){g:=func()func()func(){return func()func(){return l.mu.Unlock}};g()()()}\n", after},
		{"nested helper result", "func release[T any](l *list) func()func(){return func()func(){return l.mu.Unlock}}\n" + keep + "(){g:=release[int](l)();defer g()}\n", after},
		{"nested result stored", keep + "(){g:=func()func()func(){return func()func(){return l.mu.Unlock}};_=g()()}\n", ""},
		{"nested result safe", keep + "(){g:=func()func()func(){return func()func(){return func(){}}};g()()()}\n", ""},
		{"cyclic callback result", keep + "(){type F func() F; var g F; g=func() F{return g}; g=g(); g()}\n", after},
		{"deferred named result", keep + "(){g:=func()(u func()){defer func(){u=l.mu.Unlock}();return func(){}};g()()}\n", after},
		{"deferred helper result", "func drop(l *list)(u func()){defer func(){u=l.mu.Unlock}();return func(){}}\n" + keep + "(){drop(l)()}\n", after},
		{"uninvoked named result", keep + "(){g:=func()(u func()){defer func(){u=l.mu.Unlock}();return func(){}};_=g()}\n", ""},
		{"named unlock result", "func release(l *list) (u func()) { u = l.mu.Unlock; return }\n" + keep + "() { f := release(l); defer f() }\n", after},
		{"returned closure", "func release[T any](l *list, _ T) func() { return func(){ l.mu.Unlock() } }\n" + keep + "() { pick := release[int]; u := pick(l, 1); u() }\n", after},
		{"stored result only", "func (l *list) release() func(){ return l.mu.Unlock }\n" + keep + "() { _ = l.release() }\n", ""},
		{"returned unlock on goroutine", "func (l *list) release() func(){ return l.mu.Unlock }\n" + keep + "() { go l.release()() }\n", ""},
		{"deferred helper", "func release(l *list) { l.mu.Unlock() }\n" + keep + "() { defer release(l) }\n", after},
		{"callee with callback", "func (l *list) release() { u := l.mu.Unlock; u() }\n" + keep + "() { u := l.release; u() }\n", after},
		{"generic helper", "func release[T, U any](l *list) { l.mu.Unlock() }\n" + keep + "() { release[int, int](l) }\n", after},
		{"recursive helper", "func release(l *list) { if l.n > 0 { release(l) }; l.mu.Unlock() }\n" + keep + "() { release(l) }\n", after},
		{"goroutine helper", "func release(l *list) { l.mu.Unlock() }\n" + keep + "() { go release(l) }\n", ""},
		{"literal in a variable", keep + "() { unlock := func() { l.mu.Unlock() }; defer unlock(); l.mu.Lock() }\n", after},
		{"copied literal", keep + "() { unlock := func() { l.mu.Unlock() }; u := unlock; u() }\n", after},
		{"literal in a field", keep + "() { l.free = func() { l.mu.Unlock() }; l.free() }\n", after},
		{"passed literal", keep + "() { use(func() { l.mu.Unlock() }) }\n", after},
		{"argument of defer", keep + "() { defer use(l.mu.Unlock) }\n", after},
		{"method value", keep + "() { u := l.mu.Unlock; defer u() }\n", after},
		{"literal within a literal", keep + "() { func() { defer func() { l.mu.Unlock() }() }() }\n", after},

		{"goroutine", keep + "() { go func() { l.mu.Unlock() }() }\n", ""},
		{"method value on a goroutine", keep + "() { go l.mu.Unlock() }\n", ""},
		{"variable on a goroutine", keep + "() { work := func() { l.mu.Unlock() }; go work() }\n", ""},
		{"variable within a goroutine", keep + "() { work := func() { l.mu.Unlock() }; go func() { work() }() }\n", ""},
		{"wait group", keep + "() { var g sync.WaitGroup; g.Go(func() { l.mu.Lock(); l.mu.Unlock() }) }\n", ""},
		{"timer", keep + "() { time.AfterFunc(1, func() { l.mu.Lock(); l.mu.Unlock() }) }\n", ""},
		{"returned literal", keep + "() func() { l.mu.Lock(); return func() { l.mu.Unlock() } }\n", ""},
		{"returned variable", keep + "() func() { u := func() { l.mu.Unlock() }; return u }\n", ""},
		{"returned method value", keep + "() func() { l.mu.Lock(); return l.mu.Unlock }\n", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := rewrite(t, "", decls+types+tt.code)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
		})
	}
}

// TestEnsuresInputs keeps uses through a closure and lock receiver, but
// drops an unused input, a shadowed name and an argument used only by old.
func TestEnsuresInputs(t *testing.T) {
	out, err := rewrite(t, "", decls+`
//schedtest:ensures r == old(x) && q.mu.Held() && func() bool { n := 0; return len(args) > n }()
func f(heavy [512]int, n, x int, q *queue, args ...int) (r int) { return x }
`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "schedtest_ensures1(heavy") || !strings.Contains(out, "schedtest_ensures1(q, args, &r,") {
		t.Fatal(out)
	}
}

// TestEnsuresResults checks that an ensures takes the address of only the
// results that it names.
func TestEnsuresResults(t *testing.T) {
	out, err := rewrite(t, "", decls+"//schedtest:ensures q.n >= 0 && next == q.next\nfunc (q *queue) f() (n int, next *queue) { return 1, nil }\n")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "&n,") || !strings.Contains(out, "&next") {
		t.Errorf("want the address of next and not of n\n%s", out)
	}
}

// TestEnsuresTypeParameters checks that the code for an ensures compiles for
// each way to declare type parameters.
func TestEnsuresTypeParameters(t *testing.T) {
	for _, params := range []string{"[_ any]", "[_, T any]", "[T, _ any, K interface{ ~int }]", "[_, _ any]", "[S ~[]T, T any]"} {
		if _, err := rewrite(t, "", decls+"//schedtest:ensures r > old(n)\nfunc f"+params+"(n int) (r int) { return n + 1 }\n"); err != nil {
			t.Errorf("%s: %v", params, err)
		}
	}
	for _, tparam := range []string{"~int", "~string | ~int", "~[2]bool"} {
		if _, err := rewrite(t, "", decls+"//schedtest:ensures r == old(x)\nfunc f[T "+tparam+"](x T) (r T) { return x }\n"); err != nil {
			t.Errorf("%s: %v", tparam, err)
		}
	}
	if _, err := rewrite(t, "", decls+"//schedtest:ensures len(old(x)) == 1\nfunc f[T ~string | ~[]byte](x T) {}\n"); err == nil || !strings.Contains(err.Error(), "would share memory") {
		t.Errorf("mixed constraint: %v", err)
	}
	const box = "type box[T any] struct{ v T }\n\n//schedtest:ensures r > 0\nfunc (b *box[_]) f() (r int) { return 1 }\n"
	if _, err := rewrite(t, "", decls+box); err != nil {
		t.Error(err)
	}
}

// TestRewriteOldGo rewrites contracts of a module from before generics.
func TestRewriteOldGo(t *testing.T) {
	const code = `
//schedtest:lockorder queue.mu < queue.other
//schedtest:requires n > 0
//schedtest:ensures n == old(n)
func f(n int) {
	//schedtest:assert n > 0
}
`
	if _, err := rewrite(t, "go1.17", decls+code); err != nil {
		t.Error(err)
	}
	_, err := rewrite(t, "go1.17", decls+"//schedtest:requires !q.mu.Held()\nfunc f(q *queue) {}\n")
	if want := "p.go:20:23: q.mu.Held() needs go 1.18 or later in go.mod, not 1.17"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("want %q, got %v", want, err)
	}
}

// TestOperations checks that every stub has an operation, except the two
// that only analysis reads.
func TestOperations(t *testing.T) {
	declared := map[string]bool{LockBefore: true, LockBy: true}
	for stub := range Operations {
		declared[stub] = true
	}
	for stub := range strings.Lines(stubs) {
		name := strings.FieldsFunc(stub, func(r rune) bool { return strings.ContainsRune(" [(", r) })[1]
		if !declared[name] {
			t.Errorf("%s has no operation", name)
		}
		delete(declared, name)
	}
	for name := range declared {
		t.Errorf("no stub declares %s", name)
	}
}

func TestEnsuresAtomic(t *testing.T) {
	const fields = `
type counter = atomic.Int32
type world struct{
 mu sync.Mutex
 n counter
 atomic.Pointer[int]
}
func (w *world) step(){
 w.mu.Lock()
 w.n.Add(1)
 w.Store(nil)
 w.mu.Unlock()
}
//schedtest:ensures w.n.Load() >= 0 && w.Load() == nil
func (w *world) unlock(){w.mu.Unlock()}
`
	src := strings.Replace(decls, `"sync"`, "\"sync\"\n \"sync/atomic\"", 1) + fields
	if _, err := rewrite(t, "", src); err != nil {
		t.Fatal(err)
	}
	if _, err := rewrite(t, "", src+"func (w *world) reset(){w.n=counter{}}"); err == nil {
		t.Fatal("missed whole field assignment")
	}
}

type countedField struct {
	types.Type
	visits int
}

func (f *countedField) Underlying() types.Type {
	f.visits++
	return f.Type.Underlying()
}

// Repeated nested structs should need work proportional to the type graph.
func TestRepeatedFields(t *testing.T) {
	leaf := &countedField{Type: types.Typ[types.Int]}
	var tree types.Type = leaf
	for range 10 {
		tree = types.NewStruct([]*types.Var{
			types.NewField(0, nil, "A", tree, false),
			types.NewField(0, nil, "B", tree, false),
		}, nil)
	}
	for _, tc := range []struct {
		name  string
		check func(types.Type) bool
		want  bool
	}{
		{"copies", copiesWhole, true},
		{"reference", storedReference, false},
		{"aggregate", func(t types.Type) bool { return newWrites().aggregate(t, fieldViews{}) }, false},
	} {
		leaf.visits = 0
		tc.check(leaf)
		wantVisits := leaf.visits
		leaf.visits = 0
		if got := tc.check(tree); got != tc.want || leaf.visits != wantVisits {
			t.Errorf("%s returned %t with %d leaf visits, want %t with %d", tc.name, got, leaf.visits, tc.want, wantVisits)
		}
	}
	writes := newWrites()
	writes.fields.add([]*types.Var{tree.(*types.Struct).Field(1)})
	if !writes.aggregate(tree, fieldViews{}) {
		t.Error("missed a write to the second field of the same type")
	}
}

// TestScheduledCallbacks checks the schedtest methods by declaration,
// including a synchronous method that shares the name Go.
func TestScheduledCallbacks(t *testing.T) {
	const src = `package native
	type Scenario struct{}
	type Scheduler struct{}
	type Direct struct{}
	func (*Scenario) Go(){}
	func (*Scenario) Group(){}
	func (*Scheduler) Go(){}
	func (*Scheduler) AfterFunc(){}
	func (*Direct) Go(){}
	`
	fs := token.NewFileSet()
	file, err := parser.ParseFile(fs, "schedtest.go", src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := new(types.Config).Check(gosource.NativePath, fs, []*ast.File{file}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Scenario", "Scheduler", "Direct"} {
		for fn := range pkg.Scope().Lookup(name).Type().(*types.Named).Methods() {
			if spawns(fn) != (name != "Direct") {
				t.Error(fn)
			}
		}
	}
}

func TestEnsuresLoadedCallback(t *testing.T) {
	const code = `
var _ context.Context
type box struct{ mu sync.Mutex; n int; slot atomic.Value }
func (b *box) init() { b.slot.Store(b.mu.Unlock) }
func load[T any](p *atomic.Value) T { return p.Load().(T) }
//schedtest:ensures b.n > 0
func (b *box) Set() { b.mu.Lock(); b.n++; `
	for _, test := range []struct {
		name, body string
		release    bool
	}{
		{"method", "u:=b.slot.Load().(func());u()", true},
		{"method value", "read:=b.slot.Load;defer read().(func())()", true},
		{"helper", "f:=load[func()](&b.slot);f()", true},
		{"closure", "get:=func()any{return b.slot.Load()};get().(func())()", true},
		{"cancel field", "var v struct{stop func()};_,v.stop=context.WithCancel(context.Background());defer v.stop()", false},
		{"cancel alias", "factory:=context.WithTimeout;_,stop:=factory(context.Background(),1);func(){stop()}()", false},
		{"cancel cause", "for range 2 { _,stop:=context.WithCancelCause(context.Background());stop(nil) }", false},
		{"other source", "_,stop:=context.WithCancel(context.Background()); if b.n>1 {stop=b.slot.Load().(func())};stop()", true},
		{"unused", "_=b.slot.Load().(func())", false},
		{"scalar argument", "var slot atomic.Value;slot.Store(1);func(int){}(slot.Load().(int))", false},
		{"known callback", "u:=func()func(){return func(){}};u()()", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			src := strings.Replace(decls, `"sync"`, `"sync";"sync/atomic";"context"`, 1) + code + test.body + "}\n"
			_, err := rewrite(t, "", src)
			if test.release && (err == nil || !strings.Contains(err.Error(), "may unlock")) || !test.release && err != nil {
				t.Fatalf("release %v: %v", test.release, err)
			}
		})
	}
}

func TestOldTypeSwitchBinding(t *testing.T) {
	for _, expr := range []string{"old(k)", "old(func() int { return k }())"} {
		_, err := rewrite(t, "", decls+"//schedtest:ensures func() bool { switch k := any(2).(type) { case int: return "+expr+" == k }; return false }()\nfunc f(k int) {}\n")
		if err == nil || !strings.Contains(err.Error(), "k has no value on entry") {
			t.Errorf("%s: got %v", expr, err)
		}
	}
	_, err := rewrite(t, "", decls+"//schedtest:ensures old(func() int { switch k := any(k).(type) { case int: return k }; return 0 }()) == k\nfunc f(k int) {}\n")
	if err != nil {
		t.Fatal(err)
	}
}
