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
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}, Scopes: map[ast.Node]*types.Scope{}, Selections: map[*ast.SelectorExpr]*types.Selection{}}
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

func use(f func()) {}

`

// TestOldPlace checks the line where the rewrite saves an old value. The
// comment "saved" marks it, and want is part of the error for code where the
// place depends on more than the code tells.
func TestOldPlace(t *testing.T) {
	checkPlaces(t, decls, oldPlaces)
}

// checkPlaces rewrites the code of each test after decls.
func checkPlaces(t *testing.T, decls string, tests []placeTest) {
	for _, tt := range tests {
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
`
		release = "() { l.mu.Lock(); l.mu.Unlock() }\n"
		keep    = "//schedtest:ensures l.n > 0\nfunc (l *list) f"
	)
	for _, tt := range []struct{ name, code, want string }{
		// Nothing assigns name, only the field that leads to it.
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
		{"struct with an embedded mutex", "//schedtest:ensures l.n > 0\nfunc (l *held) f" + release, "ensures reads l.n after"},
		{"embedded pointer to one", "//schedtest:ensures l.at > 0\nfunc (l *byEmbedded) f() { l.Lock(); l.Unlock() }\n", "ensures reads l.at after"},
		{"pointer to one", "//schedtest:ensures l.n > 0\nfunc (l *cursor) g() { l.in.Lock(); l.in.Unlock() }\n", ""},
		{"count behind a pointer to one", "//schedtest:ensures l.in.n > 0\nfunc (l *cursor) g() { l.in.Lock(); l.in.n++; l.in.Unlock() }\n", "ensures reads l.in.n after"},
		{"value next to a written one", "//schedtest:ensures l.in.a > 0\nfunc (l *entry) f" + release, ""},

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
//schedtest:ensures n > 0
func f(n int) {
	//schedtest:assert n == old(n)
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

// lineOf returns the number of the first line of text that contains part.
func lineOf(text, part string) int {
	before, _, ok := strings.Cut(text, part)
	if !ok {
		return -1
	}
	return strings.Count(before, "\n") + 1
}

// placeTest is a case of TestOldPlace.
type placeTest struct{ name, code, want string }

// oldPlaces are the cases of TestOldPlace.
var oldPlaces = []placeTest{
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
	{name: "shadowed name", code: `
func f(q, other *queue) {
	q.mu.Lock() // saved
	{
		q := other
		q.mu.Lock()
		q.n++
		q.mu.Unlock()
	}
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.mu.Unlock()
}`},
	{name: "shadowed by a loop", code: `
func f(q *queue, all []*queue) {
	q.mu.Lock() // saved
	for _, q := range all {
		q.mu.Lock()
		q.mu.Unlock()
	}
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.mu.Unlock()
}`},
	{name: "shadowed by a parameter", code: `
func f(q *queue) {
	q.mu.Lock() // saved
	func(q *queue) {
		q.n++
	}(q.next)
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.mu.Unlock()
}`},
	{name: "reassigned", code: `
func f(q *queue) {
	first := q
	q.mu.Lock() // saved
	q = q.next
	q.mu.Lock()
	q.mu.Unlock()
	first.n++
	//schedtest:assert first.n == old(first.n)+1
}`},
	{name: "reassigned and released", want: "nothing tells which lock the unlock at p.go:25:2 releases", code: `
func f(q *queue) {
	first := q
	q.mu.Lock()
	q = q.next
	first.mu.Unlock()
	//schedtest:assert first.n == old(first.n)
}`},
	{name: "reassigned field", want: "nothing tells which lock the unlock at p.go:24:2 releases", code: `
func f(q, other *queue) {
	q.next.mu.Lock()
	q.next = other
	q.next.mu.Unlock()
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "reassigned through a pointer", want: "nothing tells which lock", code: `
func f(q *queue, advance func(**queue)) {
	q.mu.Lock()
	advance(&q)
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "reassigned element", want: "nothing tells which lock", code: `
func f(all []*queue, i int) {
	all[i].mu.Lock()
	i++
	all[i].mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "address of a mutex", code: `
func f() { // saved
	var mu sync.Mutex
	n := 0
	cond := sync.NewCond(&mu)
	mu.Lock()
	n++
	_ = &mu
	mu.Unlock()
	//schedtest:assert old(1) == 1
	cond.Signal()
}`},
	{name: "hand over hand", code: `
func f(q *queue) {
	q.mu.Lock()
	for q.next != nil {
		next := q.next
		next.mu.Lock() // saved
		q.mu.Unlock()
		q = next
		q.n++
		//schedtest:assert old(1) == 1
	}
	q.mu.Unlock()
}`},
	{name: "all of a slice", code: `
func f(all []*queue) {
	for _, q := range all {
		q.mu.Lock() // saved
		q.n++
		//schedtest:assert q.n == old(q.n)+1
	}
	for _, q := range all {
		q.mu.Unlock()
	}
}`},
	{name: "released by another name", want: "nothing tells which lock the unlock at p.go:24:2 releases", code: `
func f(q *queue) {
	same := q
	q.mu.Lock()
	same.mu.Unlock()
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "released by a pointer to the mutex", want: "nothing tells which lock the unlock at p.go:24:2 releases", code: `
func f(q *queue) {
	mu := &q.mu
	q.mu.Lock()
	mu.Unlock()
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "caller's lock released", code: `
func f(q *queue) {
	q.mu.Lock() // saved
	q.other.Unlock()
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.mu.Unlock()
}`},
	{name: "conditional second lock", code: `
func f(q, to *queue) {
	if q != to {
		to.mu.Lock()
	}
	q.mu.Lock() // saved
	if q != to {
		to.mu.Unlock()
	}
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.mu.Unlock()
}`},
	{name: "released by another name also locked", want: "nothing tells which lock the unlock at p.go:30:2 releases", code: `
func f(q *queue, cond bool) {
	r := q
	if cond {
		r.mu.Lock()
		r.n++
		r.mu.Unlock()
	}
	q.mu.Lock()
	q.n++
	r.mu.Unlock()
	q.n++
	//schedtest:assert q.n == old(q.n)+2
}`},
	{name: "released by a parameter also locked", want: "nothing tells which lock", code: `
func f(q, r *queue, cond bool) {
	if cond {
		r.mu.Lock()
		r.mu.Unlock()
	}
	q.mu.Lock()
	r.mu.Unlock()
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "released by a field copy also locked", want: "nothing tells which lock", code: `
type holder struct{ q *queue }

func f(q *queue, cond bool) {
	h := holder{q}
	if cond {
		h.q.mu.Lock()
		h.q.mu.Unlock()
	}
	q.mu.Lock()
	h.q.mu.Unlock()
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "conditionally released by another name also locked", want: "nothing tells which lock", code: `
func f(q *queue, cond bool) {
	r := q
	if cond {
		r.mu.Lock()
		r.mu.Unlock()
	}
	q.mu.Lock()
	if cond {
		r.mu.Unlock()
	}
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "released by another name in a loop", want: "nothing tells which lock", code: `
func f(q *queue, n int) {
	r := q
	for range n {
		r.mu.Lock()
		r.mu.Unlock()
	}
	q.mu.Lock()
	r.mu.Unlock()
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "deferred release by another name also locked", code: `
func f(q *queue, cond bool) {
	r := q
	if cond {
		r.mu.Lock()
		r.mu.Unlock()
	}
	q.mu.Lock() // saved
	defer r.mu.Unlock()
	q.n++
	//schedtest:assert q.n == old(q.n)+1
}`},
	{name: "earlier conditional lock", code: `
func f(q *queue) { // saved
	if q.n > 0 {
		q.mu.Lock()
	}
	if q.n > 0 {
		q.mu.Unlock()
	}
	q.mu.Lock()
	q.mu.Unlock()
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "element", code: `
func f(all [4]queue, key string) { // saved
	all[len(key)%4].mu.Lock()
	all[len(key)%4].mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "result of a call", code: `
func f(find func(string) *queue, key string) { // saved
	find(key).mu.Lock()
	find(key).mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "two results of a call", want: "old depends on which path reached it", code: `
func f(pick func() *queue, more bool) {
	pick().mu.Lock()
	if more {
		pick().mu.Lock()
		pick().mu.Unlock()
		pick().mu.Unlock()
	} else {
		pick().mu.Unlock()
	}
	//schedtest:assert old(1) == 1
}`},
	{name: "read lock twice", code: `
func f(q *queue) {
	q.rw.RLock() // saved
	q.rw.RLock()
	q.rw.RUnlock()
	//schedtest:assert q.n == old(q.n)
	q.rw.RUnlock()
}`},
	{name: "read lock twice, both released", code: `
func f(q *queue) { // saved
	q.rw.RLock()
	q.rw.RLock()
	q.rw.RUnlock()
	q.rw.RUnlock()
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "read lock in a loop", want: "is not held on every path", code: `
func f(q *queue) {
	for range q.n {
		q.rw.RLock()
	}
	for range q.n {
		q.rw.RUnlock()
	}
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "read or write lock", code: `
func f(q *queue, write bool) { // saved
	if write {
		q.rw.Lock()
	} else {
		q.rw.RLock()
	}
	if write {
		q.rw.Unlock()
	} else {
		q.rw.RUnlock()
	}
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "old names another variable at the lock", want: "old(q.n) means another q at the place where it is saved, p.go:22:13", code: `
func f(q, other *queue) {
	q.mu.Lock()
	{
		q := other
		q.n++
		//schedtest:assert q.n == old(q.n)+1
	}
}`},
	{name: "old names another variable on entry", want: "old(q.n) means another q at the place where it is saved", code: `
func f(q, other *queue) {
	{
		q := other
		q.n++
		//schedtest:assert q.n == old(q.n)+1
	}
}`},
	{name: "old names a field like a variable", code: `
func f(q *queue) { // saved
	n := 1
	q.n += n
	//schedtest:assert q.n == old(q.n)+n
}`},
	{name: "wait under a lock of the caller", want: "nothing tells which lock the Wait at", code: `
func f(q *queue, r *sync.Mutex) {
	r.Lock()
	for q.n == 0 {
		q.cond.Wait()
	}
	r.Unlock()
	q.n++
	//schedtest:assert q.n == old(q.n)+1
}`},
	{name: "wait under both locks", code: `
func f(q *queue, r *sync.Mutex) {
	r.Lock()
	for q.n == 0 {
		q.cond.Wait()
	} // saved
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	r.Unlock()
}`},
	{name: "wait and release", want: "nothing tells which lock the Wait at", code: `
func newQueue() *queue {
	q := &queue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}
func f(q *queue) {
	q.mu.Lock()
	for q.n == 0 {
		q.cond.Wait()
	}
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "wait in a loop of critical sections", code: `
func f(q *queue) {
	for {
		q.mu.Lock()
		q.cond.Wait()
		q.mu.Unlock()
		q.mu.Lock() // saved
		q.n++
		//schedtest:assert q.n == old(q.n)+1
		q.mu.Unlock()
	}
}`},
	{name: "released by a literal", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	unlock := func() { q.mu.Unlock() }
	unlock()
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "released by a method value", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	unlock := q.mu.Unlock
	unlock()
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "released by a copy of a literal", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	var unlock = func() { q.mu.Unlock() }
	again := unlock
	again()
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "released through a field", want: "a function value can lock or unlock at", code: `
type scope struct{ done func() }
func f(q *queue) {
	q.mu.Lock()
	s := scope{done: func() { q.mu.Unlock() }}
	s.done()
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "taken by a literal", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	lock := func() { q.mu.Lock() }
	lock()
	//schedtest:assert q.n >= old(q.n)
	q.mu.Unlock()
}`},
	{name: "one of two literals", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	leave := func() {}
	if q.n > 0 {
		leave = q.mu.Unlock
	}
	leave()
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "passed literal", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	use(func() { q.mu.Unlock() })
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "passed method value", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	use(q.mu.Unlock)
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "passed variable", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	unlock := func() { q.mu.Unlock() }
	use(unlock)
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "function computed for defer", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	defer func() func() {
		q.mu.Lock()
		return q.mu.Unlock
	}()()
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "argument of defer", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	defer print(func() int { q.mu.Lock(); return 1 }())
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "argument of go", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	go print(func() int { q.mu.Lock(); return 1 }())
	//schedtest:assert q.n >= old(q.n)
}`},
	{name: "reassigned by a literal", want: "nothing tells which lock", code: `
func f(q *queue) {
	q.mu.Lock()
	next := func() { q = q.next }
	next()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "wait in a literal", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	wait := func() { q.cond.Wait() }
	wait()
	q.mu.Unlock()
	q.mu.Lock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "literal called on the spot", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	func() { q.mu.Unlock() }()
	//schedtest:assert old(1) == 1
}`},
	{name: "literal as an iterator", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	all := func(yield func() bool) { q.mu.Unlock() }
	for range all {
	}
	//schedtest:assert old(1) == 1
}`},
	{name: "list of functions", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	drops := []func(){q.mu.Unlock}
	q.mu.Lock()
	drops[0]()
	//schedtest:assert old(1) == 1
}`},
	{name: "range over functions", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	for _, drop := range []func(){q.mu.Unlock} {
		drop()
	}
	//schedtest:assert old(1) == 1
}`},
	{name: "appended function", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	var drops []func()
	drops = append(drops, q.mu.Unlock)
	q.mu.Lock()
	drops[0]()
	//schedtest:assert old(1) == 1
}`},
	{name: "wrapped function", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	drop := sync.OnceFunc(q.mu.Unlock)
	q.mu.Lock()
	drop()
	//schedtest:assert old(1) == 1
}`},
	{name: "function from a literal", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	mk := func() (func(), int) { return q.mu.Unlock, 1 }
	drop, _ := mk()
	q.mu.Lock()
	drop()
	//schedtest:assert old(1) == 1
}`},
	{name: "function in a passed struct", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	func(j struct{ drop func() }) { j.drop() }(struct{ drop func() }{q.mu.Unlock})
	//schedtest:assert old(1) == 1
}`},
	{name: "read unlock in a function value", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.rw.RLock()
	q.rw.RLock()
	use(func() { q.rw.RUnlock() })
	q.rw.RUnlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "lock after a function value", code: `
func f(q *queue) {
	add := func() { q.mu.Lock(); q.n++; q.mu.Unlock() }
	add()
	q.mu.Lock() // saved
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.mu.Unlock()
}`},
	{name: "both released after a function value", code: `
func f(q *queue) { // saved
	add := func() { q.mu.Lock(); q.n++; q.mu.Unlock() }
	add()
	q.mu.Lock()
	q.mu.Unlock()
	//schedtest:assert old(1) == 1
}`},
	{name: "on another goroutine", code: `
func f(q *queue, group *sync.WaitGroup) { // saved
	add := func() { q.mu.Lock(); q.n++; q.mu.Unlock() }
	go add()
	go func() { add() }()
	group.Go(add)
	time.AfterFunc(time.Second, func() { add() })
	//schedtest:assert old(1) == 1
}`},
	{name: "function value on another path", code: `
func f(q *queue) { // saved
	drop := func() { q.mu.Unlock() }
	if q.n > 0 {
		drop()
		return
	}
	//schedtest:assert old(1) == 1
}`},
	{name: "deferred variable", code: `
func f(q *queue) {
	q.mu.Lock() // saved
	unlock := func() { q.mu.Unlock() }
	defer unlock()
	q.n++
	//schedtest:assert q.n == old(q.n)+1
}`},
	{name: "deferred method value", code: `
func f(q *queue) {
	q.mu.Lock() // saved
	unlock := q.mu.Unlock
	defer unlock()
	q.n++
	//schedtest:assert q.n == old(q.n)+1
}`},
	{name: "called after the assert", code: `
func f(q *queue) {
	q.mu.Lock() // saved
	unlock := func() { q.mu.Unlock() }
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	unlock()
}`},
	{name: "called before a return", code: `
func f(q *queue) {
	q.mu.Lock() // saved
	unlock := func() { q.mu.Unlock() }
	if q.n > 3 {
		unlock()
		return
	}
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	unlock()
}`},
	{name: "returned", code: `
func f(q *queue) func() {
	q.mu.Lock() // saved
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	return func() { q.mu.Unlock() }
}`},
	{name: "kept for later", code: `
func f(q *queue, later []func()) []func() {
	q.mu.Lock() // saved
	later = append(later, q.mu.Unlock)
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	return later
}`},
	{name: "balanced literals", want: "a function value can lock or unlock at", code: `
func f(q *queue, group *sync.WaitGroup) {
	n := 0
	add := func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		n++
	}
	add()
	use(add)
	use(func() {
		if !q.mu.TryLock() {
			return
		}
		defer func() { q.mu.Unlock() }()
		n++
	})
	group.Go(func() { q.mu.Lock(); q.cond.Wait(); q.mu.Unlock() })
	time.AfterFunc(time.Second, q.mu.Unlock)
	func() { q.mu.Lock(); n++; q.mu.Unlock() }()
	n++
	//schedtest:assert old(1) == 1
}`},
	{name: "balanced literal registered under the lock", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	q.mu.Lock()
	use(func() { q.mu.Lock(); q.n++; q.mu.Unlock() })
	q.n++
	//schedtest:assert q.n == old(q.n)+1
	q.mu.Unlock()
}`},
	{name: "recursive literal", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	var visit func(q *queue)
	visit = func(q *queue) {
		q.mu.Lock()
		q.n++
		q.mu.Unlock()
		if q.next != nil {
			visit(q.next)
		}
	}
	visit(q)
	//schedtest:assert old(1) == 1
}`},
	{name: "recursive literal that unlocks", want: "a function value can lock or unlock at", code: `
func f(q *queue) {
	var drop func(n int)
	drop = func(n int) {
		if n > 0 {
			drop(n - 1)
			return
		}
		q.mu.Unlock()
	}
	q.mu.Lock()
	drop(3)
	//schedtest:assert old(1) == 1
}`},
	{name: "inside a literal", code: `
func f(q *queue) {
	unlock := func() { q.mu.Unlock() }
	use(func() {
		q.mu.Lock() // saved
		defer unlock()
		q.n++
		//schedtest:assert q.n == old(q.n)+1
	})
}`},
	{name: "try lock", want: "is not held on every path", code: `
func f(q *queue) {
	if !q.mu.TryLock() {
		return
	}
	//schedtest:assert q.n == old(q.n)
	q.mu.Unlock()
}`},
	{name: "try lock released", code: `
func f(q *queue) { // saved
	if q.n > 0 && !q.mu.TryLock() || q.n == 0 {
		return
	}
	q.mu.Unlock()
	//schedtest:assert q.n == old(q.n)
}`},
	{name: "type that the code cannot name", code: `
type size struct{ n int }
func f(size size) { // saved
	//schedtest:assert size == old(size)
}`},
	{name: "type of the function", code: `
func f() {
	type size struct{ n int }
	var s size
	var mu sync.Mutex
	mu.Lock() // saved
	s.n++
	//schedtest:assert s != old(s)
}`},
	{name: "imported type", code: `
func f[T any](d time.Duration) { // saved
	//schedtest:assert d == old(d)
}`},
}
