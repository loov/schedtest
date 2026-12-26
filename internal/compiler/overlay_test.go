package compiler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/loov/schedtest/internal/gosource"
)

// checkout is resolved before any test changes the working directory.
var checkout, _ = filepath.Abs("../..")

// overlayModule writes a module that uses this checkout of schedtest and
// changes into it.
func overlayModule(t *testing.T, files map[string]string) {
	t.Helper()
	t.Setenv("GOFLAGS", "-mod=mod")
	t.Chdir(t.TempDir())
	files["go.mod"] = "module example.test/overlay\n\ngo 1.26.0\nrequire github.com/loov/schedtest v0.0.0\nreplace github.com/loov/schedtest => " + strconv.Quote(checkout) + "\n"
	for name, data := range files {
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

// testOverlay prepares the overlay for the current module and runs its
// tests with it.
func testOverlay(t *testing.T) (string, error) {
	t.Helper()
	overlay, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
	if err != nil {
		return "", err
	}
	if overlay.Tests == "" {
		t.Fatal("no overlay")
	}
	out, err := exec.Command("go", "test", "-count=1", "-overlay="+overlay.Tests, ".").CombinedOutput()
	return string(out), err
}

const overlayBox = `package box
import "sync"
type Box struct{ mu sync.Mutex; n int }
func (b *Box) Add(n int) int {b.mu.Lock();defer b.mu.Unlock();b.n+=n;return b.n}
func (b *Box) put(){ b.mu.Lock(); defer b.mu.Unlock(); b.n++ }
`

const overlayNative = `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:native
func TestNative(t *testing.T) {
	gates := 0
	schedtest.Search(t, func(r *schedtest.Run) {
		var b Box
		r.Before = func(c schedtest.Choice){if c.Label=="Box.Add"{gates++}}
		r.Go(func(a *schedtest.Actor){ b.Add(1) })
	}, schedtest.Options{Exact:true})
	if gates == 0 { t.Fatal("native call was not wrapped") }
}
`

// TestOverlayNativeAndScenario checks that one package can use native
// wrappers and generated scenarios, even with a stale generated file on disk.
func TestOverlayNativeAndScenario(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":         overlayBox,
		"native_test.go": overlayNative,
		"second_test.go": strings.Replace(overlayNative, "TestNative(", "TestSecond(", 1),
		"fill_test.go": `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:scenario Fill Box.put*2
func TestFill(t *testing.T){newFill().Test(t, schedtest.Options{})}
`,
		DefaultOutput: header + "\npackage box\nvar _ = stale\n",
	})
	if out, err := testOverlay(t); err != nil {
		t.Fatal(err, out)
	}
}

// Removing the last scenario directive must not leave the old registration
// in charge of a changed setup.
func TestOverlayRemovedScenario(t *testing.T) {
	const src = `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:scenario
func Setup(s *schedtest.Scenario) {
 var n int
 s.Go("a", func(a *schedtest.Actor){n++})
 s.Invariant(func()bool{return n==1})
}
func TestSetup(t *testing.T){schedtest.Check(t,Setup,schedtest.Options{})}
`
	overlayModule(t, map[string]string{"box_test.go": src})
	if err := (Options{Tests: true}).Generate(".", DefaultOutput); err != nil {
		t.Fatal(err)
	}
	changed := strings.NewReplacer("//schedtest:scenario", "", "n==1", "n==2").Replace(src)
	if err := os.WriteFile("box_test.go", []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), true); err != nil {
		t.Fatalf("compile without stale output: %v", err)
	}
	if out, err := testOverlay(t); err == nil || !strings.Contains(out, "invariant failed") {
		t.Fatal(err, out)
	}
}

func TestOverlayKeepHelpers(t *testing.T) {
	for _, o := range []Options{{State: "Box", Omit: "mu"}, {Native: "Box"}} {
		overlayModule(t, map[string]string{"box.go": overlayBox})
		if err := o.Generate(".", DefaultOutput); err != nil {
			t.Fatal(err)
		}
		if overlay, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false); err != nil || overlay.Tests != "" {
			t.Fatal(overlay, err)
		}
	}
}

// TestOverlayHelpersBesideScenario checks that encoders and wrappers in the
// default output stay available when the package also needs plans, unless
// they are an earlier output of the directives.
func TestOverlayHelpersBesideScenario(t *testing.T) {
	const fill = `package box
import ("testing"; "github.com/loov/schedtest")
//schedtest:scenario Fill Box.put*2
func TestFill(t *testing.T){
 newFill().Test(t, schedtest.Options{})
 `
	const kept = "//schedtest:state\ntype kept struct{ N int }\n"
	const useKept = "encodeKept(new(kept), new(schedtest.State))\n"
	const useOld = "encodeOld(new(old), new(schedtest.State))\n"
	for _, tt := range []struct {
		name   string
		opts   Options
		before string // extra test file for schedgen
		test   string
		taken  bool // the first other name for the plans exists
		// The package does not need the earlier output.
		replaced bool
		want     string
	}{
		{name: "encoder", opts: Options{State: "Box", Omit: "mu"}, test: fill + "encodeBox(new(Box), new(schedtest.State))\n}\n"},
		{name: "wrapper", opts: Options{Native: "Box"}, test: fill + "_ = scheduledBoxAdd\n}\n"},
		{name: "both", opts: Options{Native: "Box", State: "Box", Omit: "mu"}, test: fill + "_ = scheduledBoxAdd\n_ = encodeBox\n}\n"},
		{name: "taken name", opts: Options{State: "Box", Omit: "mu"}, test: fill + "_ = encodeBox\n_ = taken\n}\n", taken: true},
		{name: "unused", opts: Options{State: "Box", Omit: "mu"}, test: fill + "}\n", replaced: true},
		{name: "beside another directive", opts: Options{State: "Box", Omit: "mu"}, test: fill + "_ = encodeBox\n" + useKept + "}\n" + kept},
		{name: "beside native calls", opts: Options{State: "Box", Omit: "mu"}, before: overlayNative, test: fill + "_ = encodeBox\n}\n"},
		{name: "earlier output of a directive", opts: Options{Tests: true}, before: "package box\n//schedtest:state\ntype old struct{ N int }\n" + kept, test: fill + useKept + "}\n" + kept, replaced: true},
		{name: "removed directive", opts: Options{Tests: true}, before: "package box\n//schedtest:state\ntype old struct{ N int }\n" + kept, test: fill + useKept + useOld + "}\ntype old struct{ N int }\n" + kept, want: "undefined: encodeOld"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := map[string]string{"box.go": overlayBox}
			if tt.before != "" {
				files["before_test.go"] = tt.before
			}
			if tt.taken {
				files["schedtest_plans_test.go"] = "package box\nconst taken = true\n"
			}
			overlayModule(t, files)
			if err := tt.opts.Generate(".", DefaultOutput); err != nil {
				t.Fatal(err)
			}
			if tt.before != overlayNative {
				os.Remove("before_test.go")
			}
			if err := os.WriteFile("box_test.go", []byte(tt.test), 0600); err != nil {
				t.Fatal(err)
			}
			for _, compiled := range []bool{false, true} {
				o, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), compiled)
				if tt.want != "" {
					if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), DefaultOutput) || !strings.Contains(err.Error(), "-out") {
						t.Fatal("got", err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command("go", "test", "-count=1", "-overlay="+o.Tests, ".").CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
			}
			// schedtest explain describes the same plans, while schedgen
			// must not replace helpers that the package uses.
			report, err := (Options{Tests: true}).Explain(".", "")
			if (err == nil) != (tt.want == "") || err == nil && strings.Count(report, "selects Box.put") != 1 {
				t.Error("explain:", report, err)
			}
			err = (Options{Tests: true}).Generate(".", DefaultOutput)
			if tt.replaced != (err == nil) || !tt.replaced && tt.want == "" && !strings.Contains(err.Error(), "-out") {
				t.Error("generate:", err)
			}
		})
	}
}

// TestOverlayExternalNative checks that native directives in external test
// packages are not ignored.
func TestOverlayExternalNative(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":         overlayBox,
		"native_test.go": strings.Replace(overlayNative, "package box", "package box_test", 1),
	})
	_, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
	if err == nil || !strings.Contains(err.Error(), "external test") {
		t.Fatal("expected external native tests to be rejected", err)
	}
}

// TestStageNames checks that staged files never overwrite each other and that
// a destination cannot be replaced twice.
func TestStageNames(t *testing.T) {
	dir := t.TempDir()
	replace := map[string]string{}
	for _, dst := range []string{"a_test.go", "b_test.go"} {
		if err := stage(dir, dst, []byte(dst), replace); err != nil {
			t.Fatal(err)
		}
	}
	if replace["a_test.go"] == replace["b_test.go"] {
		t.Fatal("shared staged file", replace)
	}
	if err := stage(dir, "a_test.go", nil, replace); err == nil {
		t.Fatal("staged a destination twice")
	}
	if data, err := os.ReadFile(replace["a_test.go"]); err != nil || string(data) != "a_test.go" {
		t.Fatal("overwrote staged file", err)
	}
}

// rewriteNative runs the native overlay rewrite on one test file next to
// overlayBox.
func rewriteNative(test string) (string, error) {
	edits := map[string][]byte{}
	_, err := Options{rewritten: edits}.build([]input{{"box.go", []byte(overlayBox)}, {"box_test.go", []byte(test)}}, "")
	return string(edits["box_test.go"]), err
}

// TestNativeRewriteRejects checks that native calls the rewrite cannot gate
// correctly fail instead of running unscheduled.
func TestNativeRewriteRejects(t *testing.T) {
	for name, tc := range map[string]struct{ head, body, want string }{
		"nested":         {"", `func(){ b.Add(1) }()`, "nested function literals"},
		"go":             {"", `go b.Add(1)`, "go statements"},
		"go actor":       {"", "go func(a *st.Actor) { b.Add(1) }(a)", "go statements"},
		"go actor alias": {"", "worker := func(a *st.Actor) { b.Add(1) }; go worker(a)", "go statements"},
		"go nested":      {"", "go func(){ func(a *st.Actor){ b.Add(1) }(a) }()", "nested function literals"},
		"go indirect":    {"type AP = *st.Actor\n", "worker := func(a AP){ b.Add(1) }; go func(){ worker(a) }()", "nested function literals"},
		"go loop":        {"", "f := func(){for range 2 { func(a *st.Actor){ b.Add(1) }(a) }}; go f()", "nested function literals"},
		"dot":            {"", `b.Add(1)`, "by name"},
		"shadowed":       {"", `st := 1; _ = st; b.Add(1)`, "shadowed"},
		"generic": {"type G[T any] struct{ mu sync.Mutex }\nfunc (g *G[T]) Add(){ g.mu.Lock(); g.mu.Unlock() }\n",
			`var g G[int]; g.Add()`, "non-generic"},
		"tuple": {"func (b *Box) Put(x, y int){ b.mu.Lock(); b.n += x*y; b.mu.Unlock() }\nfunc two() (int, int) { return 1, 2 }\n",
			`b.Put(two())`, "one expression per argument"},
		"parens": {"", `(b.Add)(1)`, "without parentheses"},
	} {
		t.Run(name, func(t *testing.T) {
			imp := `st "github.com/loov/schedtest"`
			if name == "dot" {
				imp = `. "github.com/loov/schedtest"`
			}
			src := "package box\nimport (\"sync\"; \"testing\"; " + imp + ")\nvar _ sync.Mutex\n" + tc.head +
				"//schedtest:native\nfunc TestX(t *testing.T) {\n\tst.Search(t, func(r *st.Run) {\n\t\tvar b Box\n\t\tr.Go(func(a *st.Actor) {\n\t\t\t" + tc.body + "\n\t\t})\n\t}, st.Options{})\n}\n"
			if name == "dot" {
				src = strings.ReplaceAll(src, "st.", "")
			}
			out, err := rewriteNative(src)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q\n%s", err, tc.want, out)
			}
		})
	}
}

// TestNativeRewriteReach checks that the rewrite refuses every way an actor
// can run a native method without a step, and nothing else. An empty want
// accepts the actor.
func TestNativeRewriteReach(t *testing.T) {
	const add = "may run Box.Add (box.go:4) without a step"
	const list = "type list struct{ Box }\nfunc (l *list) Len() int { return l.Add(1) }\nfunc (l *list) Less(i, j int) bool { return i < j }\nfunc (l *list) Swap(i, j int) {}\n"
	const reader = "type reader interface{ Load() int64 }\ntype Q struct{ mu sync.Mutex; r reader }\nfunc(q *Q) Pop(){ q.mu.Lock(); defer q.mu.Unlock(); q.r.Load() }\n"
	const adder = "type adder interface{ Add(int) int }\n"
	const locked = "type Locked struct{ mu sync.Mutex; c *sync.Cond; ch chan int; n atomic.Int64 }\nfunc (l *Locked) lock() { l.mu.Lock() }\nfunc (l *Locked) unlock() { l.mu.Unlock() }\nfunc (l *Locked) wait() { l.c.Wait() }\nfunc (l *Locked) send() { l.ch <- 1 }\n"
	const run = "func run(a *st.Actor, f func(*st.Actor)) { f(a) }\n"
	const fault = "type Fault struct{ mu sync.Mutex }\nfunc (f *Fault) Error() string { return \"\" }\n"
	const name = "type Name struct{ Box }\n"
	const put = locked + "func (l *Locked) put(i int){ l.ch<-i }\n"
	for _, tt := range []struct{ name, head, setup, body, want string }{
		{"shadowed any", "func(b *Box) Push(x any){b.mu.Lock();b.mu.Unlock()}\n", "var q Box", "type any = int8; q.Push(1)", "shadowed"},
		{"equivalent any", "func(b *Box) Push(x any){b.mu.Lock();b.mu.Unlock()}\n", "var q Box", "type any = interface{}; q.Push(1)", ""},
		{"shadowed receiver", "", "var q Box", "type Box = int; q.Add(1)", "shadowed"},
		{"shadowed result", "type R int\nfunc(b *Box) Read() []R {b.mu.Lock();defer b.mu.Unlock();return nil}\n", "var q Box", "type R = int; q.Read()", "shadowed"},
		{"generic len", "func count[T ~chan int](ch T) int { return len(ch) }\n", "ch := make(chan int)", "count(ch)", "may run count"},
		{"generic range", "func drain[T ~chan int | ~<-chan int](ch T) { for range ch {} }\n", "ch := make(chan int)", "drain(ch)", "may run drain"},
		{"generic slice", "func count[T ~[]int](s T) int { for range s {}; return len(s) }\n", "", "count([]int{1})", ""},
		{"local locker", "type locker interface { Lock(); Unlock() }\nfunc take(l locker) { l.Lock(); l.Unlock() }\n", "", "take(&sync.Mutex{})", "may run take"},
		{"generic atomic", "func inc[T any](r interface{ And(T) T }, v T) { r.And(v) }\n", "", "inc[int64](new(atomic.Int64),1)", "may run inc"},
		{"local Load locks", reader + "type C struct{mu sync.Mutex}\nfunc(c *C) Load() int64 {c.mu.Lock();defer c.mu.Unlock();return 1}\n", "q:=&Q{r:new(C)}", "q.Pop()", "Pop runs C.Load"},
		{"atomic Load under lock", reader, "q:=&Q{r:new(atomic.Int64)}", "q.Pop()", ""},
		{"other Load signature", reader + "type C struct{mu sync.Mutex}\nfunc(c *C) Load() bool {c.mu.Lock();defer c.mu.Unlock();return true}\n", "q:=&Q{r:new(atomic.Int64)}", "q.Pop()", ""},
		{"local atomic", "type reader interface { Load() int64 }\nfunc load(r reader) { r.Load() }\n", "", "load(new(atomic.Int64))", "may run load"},
		{"unrelated load", "type reader interface { Load(bool) int64 }\ntype number int\nfunc (number) Load(bool) int64 { return 1 }\nfunc load(r reader) { r.Load(true) }\n", "", "load(number(1))", ""},
		{"helper repeated by goto", locked + "func (l *Locked) Many(n int) { again: l.send(); n--; if n>0 { goto again } }\n", "l := new(Locked)", "l.Many(2)", "Many runs Locked.send"},
		{"goto after helper", locked + "func (l *Locked) Many(n int) { l.send(); again: n--; if n>0 { goto again } }\n", "l := new(Locked)", "l.Many(2)", ""},
		{"dereferenced method", "", "f := b.Add; p := &f", "(*p)(1)", add},
		{"dereferenced closure", "", "f := func() { b.Add(1) }; p := &f", "(*p)()", add},
		{"dereferenced ordinary function", "", "f := func() {}; p := &f", "(*p)()", ""},
		{"method value", "", "", "f := b.Add; f(1); f(1)", add},
		{"method expression", "", "", "f := (*Box).Add; f(b, 1)", add},
		{"called method expression", "", "", "(*Box).Add(b, 1)", add},
		{"parenthesized close", "func shut(ch chan int) { (close)(ch) }\n", "ch := make(chan int)", "shut(ch)", "may run shut"},
		{"parenthesized len", "func count(ch chan int) int { return ((len))(ch) }\n", "ch := make(chan int)", "count(ch)", "may run count"},
		{"shadowed len", "func count(ch chan int) int { len := func(chan int) int { return 1 }; return (len)(ch) }\n", "ch := make(chan int)", "count(ch)", ""},
		{"helper", "func twice(b *Box) { b.Add(1); b.Add(1) }\n", "", "twice(b)", add},
		{"nested helper", "func twice(b *Box) { once(b) }\nfunc once(b *Box) { b.Add(1) }\n", "", "twice(b)", add},
		{"recursive helper", "func even(b *Box, n int) { if n > 0 { odd(b, n-1) } }\nfunc odd(b *Box, n int) { even(b, n-1); b.Add(1) }\n", "", "even(b, 3)", add},
		{"go callback", run, "", "go run(a, func(x *st.Actor) { b.Add(1) })", "goroutine"},
		{"go callback alias", run, "", "f := func(x *st.Actor) { b.Add(1) }; go run(a, f)", "goroutine"},
		{"go callback generic", "func run[T ~func(*st.Actor)](a *st.Actor, f T){ f(a) }\n", "", "go run(a, func(x *st.Actor){ b.Add(1) })", "goroutine"},
		{"go callback indirect", run + "func launch(a *st.Actor,b *Box){ run(a,func(x *st.Actor){b.Add(1)}) }\n", "", "go launch(a,b)", "goroutine"},
		{"go callback slice", "func run(a *st.Actor, fs ...func(*st.Actor)){ for _, f := range fs { f(a) } }\n", "", "fs:=[]func(*st.Actor){func(x *st.Actor){ b.Add(1) }}; go run(a,fs...)", "goroutine"},
		{"synchronous callback", run, "", "run(a,func(x *st.Actor){ b.Add(1) })", ""},
		{"helper in go", "func once(b *Box) { b.Add(1) }\n", "", "go once(b)", add},
		{"deferred helper", "func once(b *Box) { b.Add(1) }\n", "", "defer once(b)", add},
		{"helper in closure", "func once(b *Box) { b.Add(1) }\n", "", "func() { once(b) }()", add},
		{"helper as an argument", "func once(b *Box) { b.Add(1) }\nfunc call(f func(*Box), b *Box) { f(b) }\n", "", "call(once, b)", add},
		{"generic helper", adder + "func each[T adder](x T) { x.Add(1) }\n", "", "each(b)", add},
		{"sibling method", "func (b *Box) Two() { b.Add(1); b.Add(1) }\n", "", "b.Two()", "Two runs Box.Add (box.go:4) without a step of its own"},
		{"interface", adder, "", "var i adder = b; i.Add(1)", add},
		{"interface over a wrapper", adder + "type wrap struct{ b *Box }\nfunc (w wrap) Add(n int) int { return w.b.Add(n) }\n", "var i adder = wrap{b}", "i.Add(1)", add},
		{"interface of another package", list, "l := new(list)", "sort.Sort(l)", add},
		{"saved sort", list, "l := new(list); f:=sort.Sort", "f(l)", add},
		{"sort pointer", list, "l := new(list); f:=sort.Sort; p:=&f", "(*p)(l)", add},
		{"sort through helper", list + "func run(f func(sort.Interface), l *list){f(l)}\n", "l:=new(list)", "run(sort.Sort,l)", add},
		{"safe saved sort", "", "f:=sort.Sort", "f(sort.IntSlice{1,2})", ""},
		{"stored method", "", "var v atomic.Value; v.Store(b.Add); f := v.Load().(func(int) int)", "f(2)", add},
		{"stored closure", "", "v := new(atomic.Value); v.Store(func(){ b.Add(2) }); f := v.Load().(func())", "f()", add},
		{"cleanup outside actor", "", "t.Cleanup(func(){ b.Add(2) }); f := func(){}", "f(); b.Add(2)", ""},
		{"value from setup", "", "f := b.Add", "f(1)", add},
		{"closure from setup", "", "f := func() { b.Add(1) }", "f()", add},
		{"generic callbacks", "func run[T ~func()](fs []T) { fs[0]() }\n", "fs := []func(){func(){ b.Add(1) }}", "b.Add(2); run(fs)", add},
		{"named generic callback", "type callback interface{ ~func() }; func run[T callback](f T) { f() }\n", "f := func(){ b.Add(1) }", "run(f)", add},
		{"safe generic callback", "func run[T ~func()](fs []T) { fs[0]() }\n", "fs := []func(){func(){}}", "b.Add(2); run(fs)", ""},
		{"closure in a slice", "", "fs := []func(){func() { b.Add(1) }}", "fs[0]()", add},
		{"closure from a call", "func pick(b *Box) func() { return func() { b.Add(1) } }\n", "", "pick(b)()", add},
		{"wrapped closure", "", "f := sync.OnceFunc(func() { b.Add(1) })", "f()", add},
		{"closure in a field", "type hook struct{ run func() }\n", "h := hook{run: func() { b.Add(1) }}", "h.run()", add},
		{"copied foreign field", "", "r.Stop = func() { b.Add(1) }; f := r.Stop", "f()", add},
		{"foreign field through pointer", "", "r.Stop = func() { b.Add(1) }; p := &r.Stop; f := *p", "f()", add},
		{"foreign field through helper", "func stop(r *st.Run) func(){ return r.Stop }\n", "r.Stop = func() { b.Add(1) }; f := stop(r)", "f()", add},
		{"field of another package", "", "r.Stop = func() { b.Add(1) }", "r.Stop()", add},
		{"range over a method", "func (b *Box) Each(yield func(int) bool) { b.mu.Lock(); b.mu.Unlock(); yield(b.n) }\n", "", "for range b.Each {}", "may run Box.Each"},
		{"declared actor alias", "type A = st.Actor\nfunc work(a *A) { shared.Add(1) }\nvar shared Box\n", "r.Go(work)", "b.Add(1)", add},
		{"literal actor alias", "type AP = *st.Actor\nfunc act(b *Box) { b.Add(1) }\n", "r.Go(func(a AP){ act(b) })", "b.Add(1)", add},
		{"declared actor", "func work(a *st.Actor) { shared.Add(1) }\nvar shared Box\n", "r.Go(work)", "b.Add(1)", add},
		{"method actor", "func (b *Box) work(a *st.Actor) { b.Add(1) }\n", "r.Go(b.work)", "b.Add(1)", add},
		{"native method inside a native method", "func (b *Box) Late() { b.mu.Lock(); b.mu.Unlock(); b.Add(1) }\n", "", "b.Late()", "Late runs Box.Add (box.go:4) without a step of its own"},
		{"value receiver", "type gauge struct{ n *atomic.Int64 }\nfunc (g gauge) Get() int64 { return g.n.Load() }\n", "g := gauge{new(atomic.Int64)}", "g.Get()", "requires a non-generic pointer method"},
		{"function that sends", "func send(ch chan int) { ch <- 1 }\n", "ch := make(chan int, 2)", "send(ch)", "may run send (box_test.go:6) without a step"},
		{"closure that receives", "", "ch := make(chan int, 2); f := func() { <-ch }", "f()", "may run the function at box_test.go:10 without a step"},
		{"second operation in a helper", locked + "func (l *Locked) Both() { l.send(); l.send() }\n", "l := new(Locked)", "l.Both()", "Both runs Locked.send"},
		{"operation in a helper in a loop", locked + "func (l *Locked) Many() { for range 2 { l.send() } }\n", "l := new(Locked)", "l.Many()", "Many runs Locked.send"},
		{"lock after an atomic operation", locked + "func (l *Locked) Late() { l.n.Add(1); l.lock(); l.unlock() }\n", "l := new(Locked)", "l.Late()", "Late runs Locked.lock"},
		{"recursive method", locked + "func (l *Locked) Again(n int) { if n > 0 { l.Again(n-1) }; l.n.Add(1) }\n", "l := new(Locked)", "l.Again(2)", "Again runs Locked.Again"},
		{"once method", "type gate struct{ open func() }\nfunc (g *gate) Open() { g.open() }\nvar shared = gate{open: sync.OnceFunc(func() {})}\n", "g := &shared", "f := g.Open; f()", "may run the function at box_test.go:8"},

		{"deferred recovery", "func (b *Box) Catch() { b.mu.Lock(); if (recover)() != nil { b.n++ }; b.mu.Unlock() }\n", "", "defer b.Catch(); panic(1)", "direct recover"},
		{"nested recovery", "func (b *Box) Catch() { defer func() { recover() }(); b.mu.Lock(); b.mu.Unlock() }\n", "", "defer b.Catch()", ""},
		{"shadowed recovery", "func (b *Box) Catch() { recover := func() {}; b.mu.Lock(); recover(); b.mu.Unlock() }\n", "", "defer b.Catch()", ""},
		{"ordinary recovery", "func (b *Box) Catch() { b.mu.Lock(); recover(); b.mu.Unlock() }\n", "", "b.Catch()", ""},
		{"defer", "", "", "defer b.Add(1)", ""},
		{"unlocked", locked + "func (l *Locked) Pop() { l.mu.Lock(); l.mu.Unlock(); l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"unlock helper", locked + "func (l *Locked) Pop() { l.lock(); l.unlock(); l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"release in range", locked + "func (l *Locked) Pop() { l.mu.Lock(); for i:=range 2 { l.send(); if i==0 { l.mu.Unlock() } } }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"release after range key", locked + "func (l *Locked) slot() int { l.send();return 0 }\nfunc (l *Locked) Pop() { l.lock(); var a [1]int; for a[l.slot()]=range 2 { if a[0]==0 { l.unlock() } } }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"release in loop", locked + "func (l *Locked) Pop() { l.lock(); release:=l.unlock; for i:=0;i<2;i++ { l.send(); if i==0 { release() } } }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"jump after release", locked + "func (l *Locked) Pop() { l.lock(); i:=0; again: l.send(); if i==0 { l.unlock(); i++; goto again } }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"deferred loop release", locked + "func (l *Locked) Pop() { l.lock(); for i:=range 2 { l.send(); if i==0 { defer l.unlock() } } }\n", "l := new(Locked)", "l.Pop()", ""},
		{"break after release", locked + "func (l *Locked) Pop() { l.lock(); for { l.send(); l.unlock(); break } }\n", "l := new(Locked)", "l.Pop()", ""},
		{"release in receive", locked + "func (l *Locked) slot() int { l.ch<-1;return 0 }\nfunc (l *Locked) drop() chan int { l.unlock();return l.ch }\nfunc (l *Locked) Pop() { l.lock();var a [1]bool;select {case _,a[l.slot()]=<-l.drop():} }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.slot"},
		{"release in another receive", locked + "func (l *Locked) slot() int { l.ch<-1;return 0 }\nfunc (l *Locked) drop() chan int { l.unlock();return l.ch }\nfunc (l *Locked) Pop() { l.lock();var a [1]bool;select {case _,a[l.slot()]=<-l.ch:case <-l.drop():} }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.slot"},
		{"release in unchosen target", locked + "func (l *Locked) drop() int { l.unlock();return 0 }\nfunc (l *Locked) Pop() { l.lock();var a [1]bool;select {case _,a[l.drop()]=<-l.ch:case <-l.ch:l.send()} }\n", "l := new(Locked)", "l.Pop()", ""},
		{"switch default", locked + "func (l *Locked) Pop() { switch { default: l.send(); case l.n.Load()>0: } }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"nested default", locked + "func (l *Locked) Pop() { switch { case false: default: if true {l.send()}; case <-l.ch>0: } }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"switch default helper", locked + "func (l *Locked) ready() bool {return l.n.Load()>0}\nfunc (l *Locked) Pop() { switch { default: l.send(); case l.ready(): } }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"switch default pure condition", locked + "func (l *Locked) Pop(n int) { switch { default: l.send(); case n>0: } }\n", "l := new(Locked)", "l.Pop(0)", ""},
		{"switch first case", locked + "func (l *Locked) Pop(n int) { switch { case n>0: l.send(); case l.n.Load()>0: } }\n", "l := new(Locked)", "l.Pop(1)", ""},
		{"atomic argument", put + "func (l *Locked) Pop() { l.put(int(l.n.Load())) }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.put"},
		{"receive argument", put + "func (l *Locked) Pop() { l.put(<-l.ch) }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.put"},
		{"nested argument", put + "func id[T any](v T) T{return v}\nfunc (l *Locked) Pop() { p:=l; p.put(id(<-p.ch)) }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.put"},
		{"atomic receiver", put + "func (l *Locked) read() *Locked { l.n.Load(); return l }\nfunc (l *Locked) Pop() { l.read().put(1) }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.put"},
		{"receive receiver", put + "func (l *Locked) Pop() { c:=make(chan *Locked); (<-c).put(1) }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.put"},
		{"called closure", locked + "func (l *Locked) store(f func() int) { l.ch<-f() }\nfunc (l *Locked) Pop() { l.store(func() int { return <-l.ch }) }\n", "l := new(Locked)", "l.Pop()", "Pop runs the function"},
		{"unevaluated closure", locked + "func (l *Locked) store(f func() int) { l.ch<-1 }\nfunc (l *Locked) Pop() { l.store(func() int { return <-l.ch }) }\n", "l := new(Locked)", "l.Pop()", ""},
		{"closure argument", put + "func (l *Locked) Pop() { l.put(func() int {return <-l.ch}()) }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.put"},
		{"ordinary argument", put + "func (l *Locked) Pop() { l.put(1) }\n", "l := new(Locked)", "l.Pop()", ""},
		{"guarded argument", put + "func (l *Locked) Pop() { l.lock(); l.put(int(l.n.Load())); l.unlock() }\n", "l := new(Locked)", "l.Pop()", ""},
		{"initial unlock", locked + "func (l *Locked) Pop() { l.mu.Unlock(); l.send() }\n", "l := new(Locked); l.mu.Lock()", "l.Pop()", "Pop runs Locked.send"},
		{"initial release helper", locked + "func (l *Locked) Pop() { l.unlock(); l.send() }\n", "l := new(Locked); l.mu.Lock()", "l.Pop()", "Pop runs Locked.send"},
		{"initial release argument", put + "func (l *Locked) drop() int {l.unlock();return 1}\nfunc (l *Locked) Pop() { l.put(l.drop()) }\n", "l := new(Locked); l.mu.Lock()", "l.Pop()", "Pop runs Locked.put"},
		{"initial deferred release", locked + "func (l *Locked) Pop() { defer l.unlock(); l.send() }\n", "l := new(Locked); l.mu.Lock()", "l.Pop()", ""},
		{"release in argument", locked + "func (l *Locked) drop() int { l.unlock(); return 1 }\nfunc (l *Locked) put(i int){ l.ch<-i }\nfunc (l *Locked) Pop() { l.lock(); l.put(l.drop()) }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.put"},
		{"release in generic argument", locked + "func drop[T sync.Locker](mu T) int { mu.Unlock();return 1 }\nfunc (l *Locked) put(i int){ l.ch<-i }\nfunc (l *Locked) Pop() { l.lock(); l.put(drop(&l.mu)) }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.put"},
		{"release in closure argument", locked + "func (l *Locked) put(i int){ l.ch<-i }\nfunc (l *Locked) Pop() { l.lock(); l.put(func() int { l.unlock(); return 1 }()) }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.put"},
		{"safe argument", locked + "func (l *Locked) put(i int){ l.ch<-i }\nfunc (l *Locked) Pop() { l.lock(); l.put(1); l.unlock() }\n", "l := new(Locked)", "l.Pop()", ""},
		{"unlock through closure", locked + "func (l *Locked) Pop() { l.lock(); func(){ l.unlock() }(); l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"conditional lock", locked + "func (l *Locked) Pop(ok bool) { if ok { l.mu.Lock() }; l.send() }\n", "l := new(Locked)", "l.Pop(false)", "Pop runs Locked.send"},
		{"conditional helper", locked + "func (l *Locked) Pop(ok bool) { if ok { l.lock() }; l.send() }\n", "l := new(Locked)", "l.Pop(false)", "Pop runs Locked.send"},
		{"helper drops lock", locked + "func (l *Locked) Both() { l.lock(); defer l.unlock() }\nfunc (l *Locked) Pop() { l.Both(); l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"try lock", locked + "func (l *Locked) Pop() { l.mu.TryLock(); l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"lock in loop", locked + "func (l *Locked) Pop(n int) { for range n { l.mu.Lock() }; l.send() }\n", "l := new(Locked)", "l.Pop(0)", "Pop runs Locked.send"},
		{"lock method value", locked + "func (l *Locked) Pop() { _ = l.mu.Lock; l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"deferred lock", locked + "func (l *Locked) Pop() { defer l.mu.Lock(); l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"defer in closure", locked + "func (l *Locked) Pop() { l.lock(); func(){ defer l.unlock() }(); l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"unlock in deferred closure", locked + "func (l *Locked) Pop() { l.lock(); defer func(){ l.unlock() }(); l.wait() }\n", "l := new(Locked)", "l.Pop()", ""},
		{"deferred argument", locked + "func (l *Locked) drop() int { l.unlock(); return 1 }\nfunc (l *Locked) Pop() { l.lock(); defer println(l.drop()); l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"possible jump", locked + "func (l *Locked) Pop(ok bool) { if !ok { goto end }; l.mu.Lock(); end: l.send() }\n", "l := new(Locked)", "l.Pop(false)", "Pop runs Locked.send"},
		{"unlock through generic", locked + "func drop[T sync.Locker](mu T) { mu.Unlock() }\nfunc (l *Locked) Pop() { l.lock(); drop(&l.mu); l.send() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"deferred first helper", locked + "func (l *Locked) Pop() { defer l.send(); l.mu.Lock(); l.mu.Unlock() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"deferred first argument", locked + "func (l *Locked) count() int64 { return l.n.Load() }\nfunc (l *Locked) Pop() { defer println(l.count()) }\n", "l := new(Locked)", "l.Pop()", ""},
		{"send after return", locked + "func (l *Locked) Pop() { l.lock(); defer l.send(); l.unlock() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"send in goroutine", locked + "func (l *Locked) Pop() { l.lock(); go l.send(); l.unlock() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.send"},
		{"lock argument", locked + "func (l *Locked) begin(_ int64) { l.mu.Lock() }\nfunc (l *Locked) count() int64 { return l.n.Load() }\nfunc (l *Locked) Pop() { l.begin(l.count()); l.wait() }\n", "l := new(Locked)", "l.Pop()", "Pop runs Locked.begin"},
		{"simple lock argument", locked + "func (l *Locked) begin(_ int64) { l.mu.Lock() }\nfunc (l *Locked) Pop() { l.begin(0); defer l.unlock(); l.wait() }\n", "l := new(Locked)", "l.Pop()", ""},
		{"deferred unlock", locked + "func (l *Locked) Pop() { mu := &l.mu; mu.Lock(); defer mu.Unlock(); l.wait() }\n", "l := new(Locked)", "l.Pop()", ""},
		{"helpers under a lock", locked + "func (l *Locked) Pop() { l.lock(); defer l.unlock(); l.wait(); l.n.Add(1) }\n", "l := new(Locked)", "l.Pop()", ""},
		{"method that does not synchronize", "type plain struct{ n int }\nfunc (p *plain) Bump() { p.n++ }\n", "p := new(plain)", "p.Bump(); f := p.Bump; f(); b.Add(1)", ""},
		{"cancel parameter", "", "register := func(stop context.CancelFunc) { r.Go(func(a *st.Actor){ b.Add(1); stop(); _, stop = context.WithCancel(t.Context()); stop() }) }; register(func(){b.Add(2)})", "b.Add(3)", add},
		{"cancel short redeclaration", "type cancel = context.CancelFunc\n", "register := func(stop cancel) { r.Go(func(a *st.Actor){stop()}); if stop!=nil{return}; ctx,stop:=context.WithCancel(t.Context()); _=ctx; stop() }; register(func(){b.Add(2)})", "b.Add(3)", add},
		{"cancel case variable", "", "switch stop:=any(context.CancelFunc(func(){b.Add(2)})).(type){case context.CancelFunc: r.Go(func(a *st.Actor){stop(); _,stop=context.WithCancel(t.Context()); stop()})}", "b.Add(3)", add},
		{"cancel via pointer", "func set[T any](p *T, x T){ *p=x }\n", "_, stop:=context.WithCancel(t.Context()); set(&stop,context.CancelFunc(func(){b.Add(2)}))", "stop()", add},
		{"cancel by range", "", "_, stop:=context.WithCancel(t.Context()); for _,stop=range []context.CancelFunc{func(){b.Add(2)}} {}", "stop()", add},
		{"cancel local var", "", "f:=func(){b.Add(2)}; f(); var stop context.CancelFunc; _, stop = context.WithCancel(t.Context())", "stop()", ""},
		{"cancel initialized var", "", "f:=func(){b.Add(2)}; f(); var _, stop = context.WithCancel(t.Context())", "stop()", ""},
		{"cancel beside closures that lock", "", "f := func() { b.Add(1) }; f()", "ctx, cancel := context.WithCancel(t.Context()); b.Add(1); cancel(); _ = ctx", ""},
		{"argument", "", "", "b.Add(b.Add(1))", ""},

		{"errors.Is method", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "err := error(new(Fault))", "errors.Is(err, io.EOF)", "may run Fault.Is"},
		{"errors.Is with a concrete type", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "f := new(Fault)", "errors.Is(f, nil)", "may run Fault.Is"},
		{"errors.Is through a helper", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\nfunc eof(err error) bool { return errors.Is(err, io.EOF) }\n", "f := new(Fault)", "eof(f)", "may run Fault.Is"},
		{"errors.Is in a closure", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "f := new(Fault)", "func() { errors.Is(f, nil) }()", "may run Fault.Is"},
		{"saved errors.Is", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "f := new(Fault); is := errors.Is", "is(f, nil)", "may run Fault.Is"},
		{"errors.Is through a pointer", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "f := new(Fault); is := errors.Is; p := &is", "(*p)(f, nil)", "may run Fault.Is"},
		{"errors.Is with an embedded type", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\ntype outer struct{ *Fault }\n", "o := outer{new(Fault)}", "errors.Is(o, nil)", "may run Fault.Is"},
		{"errors.Is with an unnamed type", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "o := struct{ *Fault }{new(Fault)}", "errors.Is(o, nil)", "may run Fault.Is"},
		{"errors.Is with a value receiver", "type Fault struct{ mu *sync.Mutex }\nfunc (f Fault) Error() string { return \"\" }\nfunc (f Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "f := Fault{new(sync.Mutex)}", "errors.Is(f, nil)", "may run Fault.Is"},
		{"errors.Is with a generic type", "type Fault[T any] struct{ mu sync.Mutex; v T }\nfunc (f *Fault[T]) Error() string { return \"\" }\nfunc (f *Fault[T]) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "f := new(Fault[int])", "errors.Is(f, nil)", "may run Fault[T].Is"},
		{"errors.Is in a generic function", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\nfunc eof[E error](err E) bool { return errors.Is(err, io.EOF) }\n", "f := new(Fault)", "eof(f)", "may run Fault.Is"},
		{"errors.Is through Unwrap", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\ntype wrap struct{ err error }\nfunc (w wrap) Error() string { return \"\" }\nfunc (w wrap) Unwrap() error { return w.err }\n", "w := wrap{new(Fault)}", "errors.Is(w, nil)", "may run Fault.Is"},
		{"errors.Is under a lock", fault + "func (f *Fault) Is(error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n" + locked + "func (l *Locked) Pop(err error) { l.lock(); defer l.unlock(); errors.Is(err, io.EOF) }\n", "l := new(Locked)", "l.Pop(nil)", "Pop runs Fault.Is"},
		{"errors.Unwrap", fault + "func (f *Fault) Unwrap() error { f.mu.Lock(); f.mu.Unlock(); return nil }\n", "err := error(new(Fault))", "errors.Unwrap(err)", "may run Fault.Unwrap"},
		{"errors.Is calls Unwrap", fault + "func (f *Fault) Unwrap() error { f.mu.Lock(); f.mu.Unlock(); return nil }\n", "err := error(new(Fault))", "errors.Is(err, io.EOF)", "may run Fault.Unwrap"},
		{"errors.Is calls Unwrap with a list", fault + "func (f *Fault) Unwrap() []error { f.mu.Lock(); f.mu.Unlock(); return nil }\n", "err := error(new(Fault))", "errors.Is(err, io.EOF)", "may run Fault.Unwrap"},
		{"errors.As", fault + "func (f *Fault) As(any) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "err := error(new(Fault)); var target *Fault", "errors.As(err, &target)", "may run Fault.As"},
		{"errors.AsType", fault + "func (f *Fault) As(any) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "err := error(new(Fault))", "errors.AsType[*Fault](err)", "may run Fault.As"},
		{"errors.Is with quiet methods", fault + "func (f *Fault) Is(error) bool { return false }\nfunc (f *Fault) Unwrap() error { return nil }\nfunc (f *Fault) As(any) bool { return false }\nfunc (f *Fault) Add(n int) { f.mu.Lock(); f.mu.Unlock() }\n", "err := error(new(Fault)); f := new(Fault)", "errors.Is(err, io.EOF); errors.Is(f, io.EOF); errors.As(f, new(*Fault)); errors.Unwrap(f)", ""},
		{"errors.Is with another Is", fault + "func (f *Fault) Is(a, b error) bool { f.mu.Lock(); f.mu.Unlock(); return false }\n", "f := new(Fault)", "errors.Is(f, nil)", ""},
		{"errors.Is with a value of a type with pointer methods", "type Fault struct{ mu sync.Mutex }\nfunc (f Kind) Error() string { return \"\" }\ntype Kind int\nfunc (f *Kind) Is(error) bool { shared.Add(1); return false }\nvar shared Box\n", "k := Kind(1)", "errors.Is(k, nil)", ""},
		{"io.Copy to ReadFrom", "type Sink struct{ Box }\nfunc (s *Sink) Write(p []byte) (int, error) { return len(p), nil }\nfunc (s *Sink) ReadFrom(io.Reader) (int64, error) { s.mu.Lock(); s.mu.Unlock(); return 0, nil }\n", "s := new(Sink)", "io.Copy(s, strings.NewReader(\"x\"))", "may run Sink.ReadFrom"},
		{"io.Copy from WriteTo", "type Tap struct{ Box }\nfunc (s *Tap) Read(p []byte) (int, error) { return 0, io.EOF }\nfunc (s *Tap) WriteTo(io.Writer) (int64, error) { s.mu.Lock(); s.mu.Unlock(); return 0, nil }\n", "var s io.Reader = new(Tap)", "io.Copy(io.Discard, s)", "may run Tap.WriteTo"},
		{"io.WriteString", "type Sink struct{ Box }\nfunc (s *Sink) Write(p []byte) (int, error) { return len(p), nil }\nfunc (s *Sink) WriteString(string) (int, error) { s.mu.Lock(); s.mu.Unlock(); return 0, nil }\n", "s := new(Sink)", "io.WriteString(s, \"x\")", "may run Sink.WriteString"},
		{"io.Copy with quiet methods", "type Sink struct{ Box }\nfunc (s *Sink) Write(p []byte) (int, error) { return len(p), nil }\nfunc (s *Sink) ReadFrom(io.Reader) (int64, error) { return 0, nil }\nfunc (s *Sink) Len() int { s.mu.Lock(); s.mu.Unlock(); return 0 }\n", "s := new(Sink)", "io.Copy(s, strings.NewReader(\"x\"))", ""},
		{"fmt String", name + "func (n *Name) String() string { n.mu.Lock(); n.mu.Unlock(); return \"\" }\n", "n := new(Name)", "_ = fmt.Sprint(n)", "may run Name.String"},
		{"fmt String in a list", name + "func (n *Name) String() string { n.mu.Lock(); n.mu.Unlock(); return \"\" }\n", "n := new(Name)", "_ = fmt.Sprint([]any{n}...)", "may run Name.String"},
		{"fmt String in a slice", name + "func (n *Name) String() string { n.mu.Lock(); n.mu.Unlock(); return \"\" }\n", "n := new(Name)", "_ = fmt.Sprint([]*Name{n})", "may run Name.String"},
		{"fmt String in a field", name + "func (n *Name) String() string { n.mu.Lock(); n.mu.Unlock(); return \"\" }\ntype card struct{ N *Name }\n", "c := &card{new(Name)}", "_ = fmt.Sprint(c)", "may run Name.String"},
		{"fmt Format", name + "func (n *Name) Format(fmt.State, rune) { n.mu.Lock(); n.mu.Unlock() }\n", "n := new(Name)", "_ = fmt.Sprintf(\"%v\", n)", "may run Name.Format"},
		{"fmt error", "type Bad struct{ Box }\nfunc (b *Bad) Error() string { b.mu.Lock(); b.mu.Unlock(); return \"\" }\n", "err := error(new(Bad))", "_ = fmt.Sprint(err)", "may run Bad.Error"},
		{"t.Log String", name + "func (n *Name) String() string { n.mu.Lock(); n.mu.Unlock(); return \"\" }\n", "n := new(Name)", "t.Log(n)", "may run Name.String"},
		{"fmt with several results", name + "func (n *Name) String() string { n.mu.Lock(); n.mu.Unlock(); return \"\" }\nfunc pair() (int, *Name) { return 1, nil }\n", "", "_ = fmt.Sprint(pair())", "may run Name.String"},
		{"fmt with quiet methods", name + "func (n *Name) String() string { return \"\" }\n", "n := new(Name)", "_ = fmt.Sprint(n, b, b.n); t.Log(n, b, []*Box{b}); a.Fatalf(\"%v\", b)", ""},
		{"fmt of a value of a type with pointer methods", name + "type Num int\nfunc (n *Num) String() string { shared.Add(1); return \"\" }\nvar shared Box\n", "n := Num(1)", "_ = fmt.Sprint(n)", ""},
		{"unknown package", "", "", "template.HTMLEscaper(b)", add},
		{"unknown package with an interface", "", "x := any(b)", "template.HTMLEscaper(x)", add},
		{"unknown package with quiet methods", name + "type quiet struct{}\nfunc (quiet) Add(int) {}\n", "q := quiet{}", "template.HTMLEscaper(q, 1, \"x\")", ""},
		{"packages that call no methods", "", "l := stdlist.New(); var v atomic.Value; var p atomic.Pointer[Box]", "l.PushBack(b); v.Store(b); p.Store(b); _ = slices.Contains([]*Box{b}, b); runtime.KeepAlive(b)", ""},
		{"local callback with any", "", "report := func(v any) {}", "report(b)", ""},
		{"nested actor", "", "", "r.Go(func(c *st.Actor) { b.Add(1) })", ""},
		{"helper without a native call", "func bump(n int) int { return n + 1 }\n", "", "b.Add(bump(1))", ""},
		{"interface without a native method", "type namer interface{ Name() string }\ntype tag struct{}\nfunc (tag) Name() string { return \"\" }\n", "var i namer = tag{}", "b.Add(len(i.Name()))", ""},
		{"calls outside actors", "func once(b *Box) { b.Add(1) }\n", "once(b); defer func() { f := b.Add; f(1) }(); t.Cleanup(func() { once(b) }); r.Stop = func() { once(b) }", "ctx, cancel := context.WithCancel(t.Context()); b.Add(1); cancel(); _ = ctx", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := rewriteNative(`package box
import (stdlist "container/list"; "context"; "errors"; "fmt"; "io"; "runtime"; "slices"; "sort"; "strings"; "sync"; "sync/atomic"; "testing"; "text/template"; st "github.com/loov/schedtest")
var _ sync.Mutex; var _ = stdlist.New; var _ = errors.New; var _ = fmt.Sprint; var _ = io.EOF; var _ = runtime.KeepAlive; var _ = slices.Contains[[]int]; var _ = strings.NewReader; var _ = template.New
var _ = sort.Sort
var _ context.Context; var _ atomic.Bool
` + tt.head + `//schedtest:native
func TestX(t *testing.T) {
	st.Search(t, func(r *st.Run) {
		b := new(Box)
		` + tt.setup + `
		r.Go(func(a *st.Actor) { b.Add(1) })
		r.Go(func(a *st.Actor) { ` + tt.body + ` })
	}, st.Options{})
}
`)
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want) || !strings.HasPrefix(err.Error(), "box_test.go:")) {
				t.Fatalf("got %v, want %q\n%s", err, tt.want, out)
			}
		})
	}
}

// TestOverlayNativeMethods runs each method after one that locks on entry.
// Two actors that take two steps each have 20 schedules. A method that does
// not synchronize gets no step, which leaves 6.
func TestOverlayNativeMethods(t *testing.T) {
	var methods, runs strings.Builder
	for _, tt := range []struct {
		name, body string
		paths      int
	}{
		{"Mutex", "s.mu.Lock(); s.n++; s.mu.Unlock()", 20},
		{"Write", "s.rw.Lock(); defer s.rw.Unlock(); s.n++", 20},
		{"Read", "s.rw.RLock(); defer s.rw.RUnlock(); _ = s.n", 20},
		{"Try", "if s.rw.TryLock() { s.rw.Unlock() }", 20},
		{"Early", "if s.off { return }; s.mu.Lock(); defer s.mu.Unlock(); s.n++", 20},
		{"Compute", "d := s.n + 1; s.mu.Lock(); s.n += d; s.mu.Unlock()", 20},
		{"Helper", "s.lock(); defer s.mu.Unlock(); s.n++", 20},
		{"Send", "s.ch <- 1", 20},
		{"Select", "select { case <-s.ch: default: }", 20},
		{"Wait", "s.wg.Wait()", 20},
		{"Broadcast", "s.cond.Broadcast()", 20},
		{"Atomic", "s.at.Add(1)", 20},
		{"Once", "s.once.Do(func() { s.n++ })", 20},
		{"Plain", "s.n++", 6},
	} {
		methods.WriteString("func (s *Set) " + tt.name + "() { " + tt.body + " }\n")
		runs.WriteString("\tcheck(t, \"" + tt.name + "\", " + strconv.Itoa(tt.paths) + ", func(r *schedtest.Scenario) { s := &Set{ch: make(chan int, 2)}; r.Group(\"w\", 2, func(a *schedtest.Actor) { s.First(); s." + tt.name + "() }) })\n")
	}
	overlayModule(t, map[string]string{
		"set.go": `package set
import ("sync"; "sync/atomic")
type Set struct{ mu sync.Mutex; rw sync.RWMutex; wg sync.WaitGroup; once sync.Once; cond sync.Cond; at atomic.Int64; ch chan int; n int; off bool }
func (s *Set) First() { s.mu.Lock(); defer s.mu.Unlock(); s.n++ }
func (s *Set) lock() { s.mu.Lock() }
` + methods.String(),
		"set_test.go": `package set
import ("testing"; "github.com/loov/schedtest")
func check(t *testing.T, name string, want int, setup func(*schedtest.Scenario)) {
	st, err := schedtest.Explore(t, setup, schedtest.Options{Exhaustive: true})
	if err != nil || st.Runs != want { t.Errorf("%s: %d paths, want %d: %v", name, st.Runs, want, err) }
}
//schedtest:native
func TestSet(t *testing.T) {
` + runs.String() + "}\n",
	})
	if out, err := testOverlay(t); err != nil {
		t.Fatal(err, out)
	}
}

// TestNativeRewriteLabels checks that a nested actor literal is rewritten and
// that the gate label does not depend on the schedtest import name.
func TestNativeRewriteLabels(t *testing.T) {
	out, err := rewriteNative(`package box
import ("testing"; sched "github.com/loov/schedtest")
type alias = Box
//schedtest:native
func TestX(t *testing.T) {
	sched.Search(t, func(r *sched.Run) {
		var b alias
		r.Go(func(a *sched.Actor) {
			r.Go(func(c *sched.Actor) { n := 1; b.Add(n) })
		})
	}, sched.Options{})
}
`)
	if err != nil || !strings.Contains(out, `_schedActor:=c;`) || !strings.Contains(out, `_schedActor.Enter("Box.Add",func(_schedState *sched.State){`) || !strings.Contains(out, `_schedState.Uint64(uint64(n))`) || !strings.Contains(out, `_schedState.Uint64(uint64(_sched0))`) {
		t.Fatal(err, out)
	}
}

// TestNativeShadowedConversion checks that a local declaration cannot
// intercept conversions in a generated scalar encoder.
func TestNativeShadowedConversion(t *testing.T) {
	out, err := rewriteNative(`package box
import sched "github.com/loov/schedtest"
//schedtest:native
func start(r *sched.Run) {
	var b Box
	r.Go(func(a *sched.Actor) {
		type label string
		text := label("x")
		uint64 := len(text)
		b.Add(uint64)
	})
}
`)
	if err != nil || !strings.Contains(out, `_schedState.String(string(text))`) || !strings.Contains(out, `_schedState.Add("uint64",uint64)`) {
		t.Fatal(err, out)
	}
}

// TestNativeImportNames checks that generated import names avoid package
// declarations.
func TestNativeImportNames(t *testing.T) {
	code, err := (Options{Native: "Box"}).compile("box.go", []byte(`package example
 import (ctx "context"; "sync"; "time")
 var context = 1
 type Box struct{m sync.Mutex; d time.Duration}
 func(b *Box) Wait(d time.Duration){b.m.Lock();defer b.m.Unlock();b.d=d}
 func(b *Box) Ctx(c ctx.Context){b.m.Lock();defer b.m.Unlock();_=c}
 `))
	if err != nil || !strings.Contains(string(code), `"time"`) || !strings.Contains(string(code), `context2 "context"`) {
		t.Fatal(err, string(code))
	}
}

// TestOverlayDetachedDirective checks that the overlay and the generator agree
// on which comments are directives.
func TestOverlayDetachedDirective(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go": overlayBox,
		"box_test.go": `package box
import "github.com/loov/schedtest"
//schedtest:scenario

func Fill(s *schedtest.Scenario) {}
`,
	})
	_, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
	if err == nil || !strings.Contains(err.Error(), "box_test.go:3:1: //schedtest:scenario must be in the doc comment") {
		t.Fatal("expected a detached directive error", err)
	}
}

// TestOverlayLineComment checks that a //line comment does not hide that
// a native directive is in a test file.
func TestOverlayLineComment(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go":      overlayBox,
		"box_test.go": strings.Replace(overlayNative, "//schedtest:native", "//line box.y:1\n//schedtest:native", 1),
	})
	if out, err := testOverlay(t); err != nil {
		t.Fatal(err, out)
	}
}

// TestExternalTestDirectiveScan checks that the overlay and the generator
// read external test files alike: a directive in a string literal does not
// count, and a detached one is rejected.
func TestExternalTestDirectiveScan(t *testing.T) {
	const scenario = "package box\nimport (\"testing\"; \"github.com/loov/schedtest\")\n//schedtest:scenario Fill Box.put*2\nfunc TestFill(t *testing.T){ newFill().Test(t, schedtest.Options{}) }\n"
	for _, tt := range []struct{ internal, xtest, want string }{
		{scenario, "package box_test\nconst doc = `\n//schedtest:scenario Q Box.put\n`\n", ""},
		{scenario, "package box_test\n//schedtest:scenario\n\nfunc Fill() {}\n", "external test"},
		{"package box\n", "package box_test\n//schedtest:scenario\n\nfunc Fill() {}\n", "external test"},
	} {
		overlayModule(t, map[string]string{"box.go": overlayBox, "box_test.go": tt.internal, "doc_test.go": tt.xtest})
		_, overlayErr := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
		genErr := (Options{Tests: true}).Generate(".", DefaultOutput)
		for _, err := range []error{overlayErr, genErr} {
			if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
				t.Errorf("%q: %v", tt.xtest, err)
			}
		}
	}
}

// TestOverlayPackageDirectives checks that a scenario declared in a
// non-test file is generated for the test build.
func TestOverlayPackageDirectives(t *testing.T) {
	overlayModule(t, map[string]string{
		"box.go": overlayBox + "\n//schedtest:scenario Fill Box.put*2\n",
		"box_test.go": `package box
import ("testing"; "github.com/loov/schedtest")
func TestFill(t *testing.T){ newFill().Test(t, schedtest.Options{}) }
`,
	})
	if out, err := testOverlay(t); err != nil {
		t.Fatal(err, out)
	}
}

// TestOverlayTrackedSymmetry runs a generated plan whose interchangeable
// actors write an index-tracked array, with rollback audit and symmetry.
func TestOverlayTrackedSymmetry(t *testing.T) {
	overlayModule(t, map[string]string{
		"write_test.go": `package write
import ("testing"; "github.com/loov/schedtest")
//schedtest:scenario
func Write(s *schedtest.Scenario){
	var table [129]int
	var marker string
	s.Group("write",3,func(a *schedtest.Actor){
		i:=a.Choose("slot",3)
		a.Step("update")
		table[i]++
		a.Step("flag")
		marker="done"
	})
	s.Invariant(func()bool{return marker==""||table[0]+table[1]+table[2]>0})
}
func TestWrite(t *testing.T){
	full := newWrite().Test(t, schedtest.Options{Compact:true, Audit:true})
	sym := newWrite().Test(t, schedtest.Options{Compact:true, Audit:true, Symmetry:true})
	if sym.States >= full.States { t.Fatalf("symmetry kept %d of %d states", sym.States, full.States) }
}
`,
	})
	out, err := testOverlay(t)
	if err != nil {
		t.Fatal(err, out)
	}
	if strings.Contains(out, "no test files") {
		t.Fatal(out)
	}
	src, err := os.ReadFile("write_test.go")
	if err != nil {
		t.Fatal(err)
	}
	code, err := (Options{Tests: true}).compile("write_test.go", src)
	for _, part := range []string{"TrackArray", "ApplyTracked", "plan.Canonical"} {
		if err != nil || !strings.Contains(string(code), part) {
			t.Fatal("generated plan lacks", part, err)
		}
	}
}

// TestDirectiveErrors checks that the overlay, Generate and Explain reject
// the same directives that would have no effect. The package also has a
// valid scenario, whose generation must not hide the mistake.
func TestDirectiveErrors(t *testing.T) {
	const valid = "package box\nimport \"github.com/loov/schedtest\"\n//schedtest:scenario Fill Box.put*2\ntype num struct{ N int }\nvar _ schedtest.Options\n"
	for _, tt := range []struct{ file, text, want string }{
		{"box_test.go", "//schedtest:actor\n\nfunc Lost(a *schedtest.Actor, w *num){ a.Step(\"x\"); w.N++ }", ":6:1: //schedtest:actor must be in the doc comment"},
		{"box_test.go", "//schedtest:actr\nfunc Lost(a *schedtest.Actor, w *num){ a.Step(\"x\"); w.N++ }", "unknown directive //schedtest:actr"},
		{"box_test.go", "// schedtest:actor\nfunc Lost(a *schedtest.Actor, w *num){ a.Step(\"x\"); w.N++ }", "without a space"},
		{"box_test.go", "///schedtest:actor\nfunc Lost(a *schedtest.Actor, w *num){ a.Step(\"x\"); w.N++ }", "write //schedtest:actor with two slashes"},
		{"box_test.go", "//schedtest:actor Lost\nfunc Lost(a *schedtest.Actor, w *num){ a.Step(\"x\"); w.N++ }", "//schedtest:actor takes no arguments"},
		{"box_test.go", "//schedtest:state\n\ntype other struct{ N int }", "//schedtest:state must be in the doc comment"},
		{"box_test.go", "//schedtest:queued\n\n//schedtest:scenario\nfunc Lost(s *schedtest.Scenario){ ch := make(chan int, 1); s.Go(\"a\", func(a *schedtest.Actor){ ch <- 1 }) }", "//schedtest:queued must be next to //schedtest:scenario"},
		{"box_test.go", "//schedtest:atomic\nfunc helper(a *schedtest.Actor,w *num){a.Step(\"x\");w.N++}", "//schedtest:atomic must be in the doc comment of a method"},
		{"box_test.go", "//schedtest:atomic\n\nfunc (n *num) add(){ n.N++ }", "//schedtest:atomic must be in the doc comment"},
		{"box_test.go", "//schedtest:native all\nfunc helper(){}", "//schedtest:native takes no arguments"},
		{"native.go", "//schedtest:native\n", "//schedtest:native must be in a test file"},
		{"x_test.go", "//schedtest:scenari\n", "unknown directive //schedtest:scenari"},
		{"x_test.go", "//schedtest:atomic Box.put\n", "external test packages cannot hold //schedtest:atomic"},
	} {
		files := map[string]string{"box.go": overlayBox, "box_test.go": valid}
		switch tt.file {
		case "box_test.go":
			files[tt.file] += tt.text + "\n"
		case "native.go":
			files[tt.file] = "package box\n" + tt.text
		case "x_test.go":
			files[tt.file] = "package box_test\n" + tt.text
		}
		overlayModule(t, files)
		_, overlayErr := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
		_, explainErr := (Options{Tests: true}).Explain(".", "")
		for name, err := range map[string]error{
			"overlay":  overlayErr,
			"generate": (Options{Tests: true}).Generate(".", DefaultOutput),
			"explain":  explainErr,
		} {
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("%s: %q: got %v, want %q", name, tt.text, err, tt.want)
			}
		}
	}
}

// TestContractDirectives checks that the generator accepts the contracts
// the interpreter reads, in package, test and external test files.
func TestContractDirectives(t *testing.T) {
	const contracts = `
//schedtest:lockorder box.a box.b
//schedtest:invariant b.n >= 0
type box struct{ a, b sync.Mutex; n int }
//schedtest:requires n > 0
//schedtest:ensures b.n > 0
func (b *box) add(n int) {
	//schedtest:snapshot before = b.n
	b.n += n
	//schedtest:assert b.n == before + n
}
`
	overlayModule(t, map[string]string{
		"box.go":      overlayBox + contracts,
		"box_test.go": "package box\n//schedtest:scenario\tFill\tBox.put*2\n//schedtest:requires n > 0\nfunc helper(n int) {}\n",
		"x_test.go":   "package box_test\nimport \"sync\"\n" + contracts,
	})
	if _, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false); err != nil {
		t.Error("overlay:", err)
	}
	if report, err := (Options{Tests: true}).Explain(".", ""); err != nil || !strings.Contains(report, "selects Box.put") {
		t.Error("explain:", report, err)
	}
	if err := (Options{Tests: true}).Generate(".", DefaultOutput); err != nil {
		t.Error("generate:", err)
	}
}

// late is a context that ends without stopping the go commands it runs, as
// when it ends between two of them.
type late struct{ context.Context }

// Err reports that the context ended.
func (late) Err() error { return context.Canceled }

// TestOverlayCustomOutput checks that the overlay leaves out a package
// with schedgen output under another name, also when that output belongs
// to another build.
func TestOverlayCustomOutput(t *testing.T) {
	for _, line := range []string{"", "//go:build other\n\n"} {
		overlayModule(t, map[string]string{
			"box.go":        overlayBox,
			"box_test.go":   "package box\n//schedtest:scenario Fill Box.put*2\n",
			"plans_test.go": header + "\n\n" + line + "package box\n",
		})
		overlay, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
		if err != nil || overlay.Tests != "" || overlay.Skipped["example.test/overlay"] != "plans_test.go" {
			t.Errorf("%q: got %+v, %v", line, overlay, err)
		}
	}
}

// TestOverlayOtherOutput checks that schedgen output under another name
// leaves out only the plans it holds. Encoders and native wrappers are no
// plans, and output for another build does not update the default output.
func TestOverlayOtherOutput(t *testing.T) {
	const fill = "package box\nimport (\"testing\"; \"github.com/loov/schedtest\")\n//schedtest:scenario Fill Box.put*2\nfunc TestFill(t *testing.T){ newFill().Test(t, schedtest.Options{}) }\n"
	const kept = "package box\n//schedtest:state\ntype kept struct{ N int }\n"
	for _, tt := range []struct {
		name, test string
		opts       Options
		constraint string
		stale      bool
		skipped    string
	}{
		{name: "encoders", test: fill, opts: Options{State: "Box", Omit: "mu"}},
		{name: "wrappers", test: fill, opts: Options{Native: "Box"}},
		{name: "encoders of a directive", test: kept, opts: Options{Tests: true}, skipped: "other_test.go"},
		{name: "plans", test: fill, opts: Options{Tests: true}, skipped: "other_test.go"},
		{name: "plans of another build", test: fill, opts: Options{Tests: true}, constraint: "//go:build other\n\n", stale: true},
	} {
		overlayModule(t, map[string]string{"box.go": overlayBox, "box_test.go": tt.test})
		if err := tt.opts.Generate(".", "other_test.go"); err != nil {
			t.Fatal(tt.name, err)
		}
		if tt.constraint != "" {
			code, err := os.ReadFile("other_test.go")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile("other_test.go", []byte(strings.Replace(string(code), "package box", tt.constraint+"package box", 1)), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if tt.stale {
			if err := os.WriteFile(DefaultOutput, []byte(header+"\n\npackage box\n\nvar _ = stale\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		o, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
		if err != nil || o.Skipped["example.test/overlay"] != tt.skipped || (o.Tests == "") != (tt.skipped != "") {
			t.Errorf("%s: got %+v, %v", tt.name, o, err)
			continue
		}
		if out, err := exec.Command("go", "test", "-count=1", "-overlay="+o.Tests, ".").CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", tt.name, err, out)
		}
	}
}

// TestOverlayOutdated checks that plans under another name are compared with
// the source they came from, whichever input flags schedgen had.
func TestOverlayOutdated(t *testing.T) {
	const fill = "package box\n//schedtest:scenario Fill Box.put*2\n"
	generate := func(in, out string, tests bool) func() error {
		return func() error { return (Options{Tests: tests}).Generate(in, out) }
	}
	encoders := func() error { return (Options{State: "Box", Omit: "mu"}).Generate(".", "plans_test.go") }
	edit := func(old, new string) func() error {
		return func() error {
			return os.WriteFile("box.go", []byte(strings.Replace(overlayBox, old, new, 1)), 0600)
		}
	}
	for _, tt := range []struct {
		name     string
		files    map[string]string
		steps    []func() error
		outdated string
		err      string
	}{
		{name: "current", steps: []func() error{generate(".", "plans_test.go", true)}},
		{name: "changed method", steps: []func() error{generate(".", "plans_test.go", true), edit("b.n++", "b.n--")}, outdated: "plans_test.go"},
		{name: "moved line", steps: []func() error{generate(".", "plans_test.go", true), edit("\n", "\n\n")}, outdated: "plans_test.go"},
		{name: "directives outside tests", files: map[string]string{"box.go": overlayBox + "//schedtest:scenario Fill Box.put*2\n", "box_test.go": "package box\n"}, steps: []func() error{generate(".", "plans_test.go", false)}},
		{name: "part of the package", files: map[string]string{"box.go": overlayBox + "//schedtest:scenario Fill Box.put*2\n", "box_test.go": "package box\n//schedtest:scenario Other Box.put*3\n"}, steps: []func() error{generate("box.go", "plans_test.go", true)}},
		{name: "without tests", files: map[string]string{"box.go": overlayBox + "//schedtest:scenario Fill Box.put*2\n", "box_test.go": "package box\n//schedtest:scenario Other Box.put*3\n"}, steps: []func() error{generate(".", "plans_test.go", false)}},
		{name: "two outputs", files: twoBoxes(""), steps: []func() error{generate("a.go", "plans_test.go", true), generate("b.go", "more_test.go", true)}},
		{name: "one of two outputs", files: twoBoxes(""), steps: []func() error{generate("a.go", "plans_test.go", true), generate("b.go", "more_test.go", true), func() error {
			return os.WriteFile("b.go", []byte(twoBoxes("+1")["b.go"]), 0600)
		}}, outdated: "more_test.go"},
		{name: "removed directive", steps: []func() error{generate(".", "plans_test.go", true), func() error { return os.Remove("box_test.go") }}, outdated: "plans_test.go"},
		{name: "unsupported now", steps: []func() error{generate(".", "plans_test.go", true), edit("b.n++", "go b.put()")}, outdated: "plans_test.go", err: "box.go:"},
		{name: "encoders", steps: []func() error{encoders, edit("n int", "n, m int")}, outdated: "plans_test.go"},
		{name: "current encoders", steps: []func() error{encoders, edit("b.n++", "b.n--")}},
		{name: "encoders replaced by plans", steps: []func() error{func() error { return (Options{State: "Box", Omit: "mu"}).Generate(".", DefaultOutput) }, edit("n int", "n, m int")}},
		{name: "encoders in use in the default output", files: map[string]string{"box.go": overlayBox, "box_test.go": fill + "var _ = encodeBox\n"}, steps: []func() error{func() error { return (Options{State: "Box", Omit: "mu"}).Generate("box.go", DefaultOutput) }, edit("n int", "n, m int")}, outdated: DefaultOutput},
		{name: "encoders without flags", steps: []func() error{encoders, func() error {
			data, err := os.ReadFile("plans_test.go")
			if err != nil {
				return err
			}
			lines := strings.SplitN(string(data), "\n", 3)
			return os.WriteFile("plans_test.go", []byte(lines[0]+"\n"+lines[2]), 0600)
		}, edit("n int", "n, m int")}},
		{name: "wrappers", steps: []func() error{func() error { return (Options{Native: "Box", Tests: true}).Generate("box.go", "plans_test.go") }, edit("func (b *Box) put", "func (b *Box) Take(){ b.mu.Lock(); b.mu.Unlock() }\nfunc (b *Box) put")}, outdated: "plans_test.go"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			files := tt.files
			if files == nil {
				files = map[string]string{"box.go": overlayBox, "box_test.go": fill}
			}
			overlayModule(t, files)
			for _, step := range tt.steps {
				if err := step(); err != nil {
					t.Fatal(err)
				}
			}
			o, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
			if err != nil {
				t.Fatal(err)
			}
			for path, err := range o.Outdated {
				if filepath.Base(path) != tt.outdated || (err == nil) != (tt.err == "") || err != nil && !strings.Contains(err.Error(), tt.err) {
					t.Errorf("%s is out of date: %v", path, err)
				}
			}
			if (len(o.Outdated) == 1) != (tt.outdated != "") {
				t.Errorf("got %v, want %q", o.Outdated, tt.outdated)
			}
		})
	}
}

// twoBoxes has a scenario in each of two files that compile on their own.
func twoBoxes(add string) map[string]string {
	const src = "package box\nimport \"sync\"\ntype %[1]s struct{ mu sync.Mutex; n int }\nfunc (b *%[1]s) put(){ b.mu.Lock(); b.n = b.n+1%[2]s; b.mu.Unlock() }\n//schedtest:scenario Fill%[1]s %[1]s.put*2\n"
	return map[string]string{"a.go": fmt.Sprintf(src, "A", ""), "b.go": fmt.Sprintf(src, "B", add)}
}

// TestOverlayTarget compiles blocks of a package that builds only where int
// has 32 bits, on a command that was built for another platform.
func TestOverlayTarget(t *testing.T) {
	const model = "package box\nimport (\"unsafe\"; \"github.com/loov/schedtest\")\nconst _ = uint(4 - unsafe.Sizeof(0))\nfunc model(s *schedtest.Scenario) { var n int32; s.Go(\"a\", func(a *schedtest.Actor) { for i := range int32(9) { n += i * i } }) }\n"
	overlayModule(t, map[string]string{"box_test.go": model})
	t.Setenv("GOOS", "linux")
	t.Setenv("GOARCH", "386")
	gosource.Installed = true
	defer func() { gosource.Installed = false }()
	if o, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), true); err != nil || o.Blocks == 0 {
		t.Fatalf("compiled %d blocks: %v", o.Blocks, err)
	}
}

// TestOverlayCanceled checks that compiling blocks stops with its context.
func TestOverlayCanceled(t *testing.T) {
	overlayModule(t, map[string]string{"box_test.go": "package box\nimport \"github.com/loov/schedtest\"\nfunc model(s *schedtest.Scenario) { n := 0; s.Go(\"a\", func(a *schedtest.Actor) { for i := range 9 { n += i * i } }) }\n"})
	for _, want := range []error{nil, context.Canceled} {
		build := gosource.Build{}
		if want != nil {
			build.Context = late{context.Background()}
		}
		o, err := BuildOverlay(build, ".", t.TempDir(), true)
		if !errors.Is(err, want) || want == nil && o.Blocks == 0 {
			t.Errorf("compiled %d blocks: got %v, want %v", o.Blocks, err, want)
		}
	}
}

// TestSourceOverlay generates, explains and stages a plan for a method that
// only an -overlay in GOFLAGS has. The overlay file has a relative path,
// which the go command resolves in the current directory.
func TestSourceOverlay(t *testing.T) {
	overlayModule(t, map[string]string{
		"box/box.go":      overlayBox,
		"box/box_test.go": "package box\n",
		"new_box":         overlayBox + "func (b *Box) late(){ b.mu.Lock(); b.n++; b.mu.Unlock() }\n",
		"new_test":        "package box\n//schedtest:scenario Fill Box.late*2\n",
		"new_gen":         header + "\npackage box\nvar _ = stale\n",
	})
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	replace := map[string]string{}
	for name, from := range map[string]string{"box.go": "new_box", "box_test.go": "new_test", DefaultOutput: "new_gen"} {
		replace[filepath.Join(dir, "box", name)] = filepath.Join(dir, from)
	}
	if _, err := writeOverlay("overlay.json", replace); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOFLAGS", "-mod=mod -overlay=overlay.json")
	report, err := (Options{Tests: true}).Explain("box", "")
	if err != nil || !strings.Contains(report, "selects Box.late") {
		t.Error("explain:", report, err)
	}
	overlay, err := BuildOverlay(gosource.Build{}, "./box", t.TempDir(), false)
	if err != nil || overlay.Tests == "" {
		t.Errorf("overlay: %+v, %v", overlay, err)
	}
	if err := (Options{State: "Box", Omit: "mu"}).Generate("box/box.go", "box/state.go"); err != nil {
		t.Error("generate from a file:", err)
	}
	if err := (Options{Tests: true}).Generate("box", filepath.Join("box", DefaultOutput)); err != nil {
		t.Error("generate:", err)
	}
	if data, err := os.ReadFile(filepath.Join("box", DefaultOutput)); err != nil || !strings.Contains(string(data), "Box.late") {
		t.Errorf("generated %v\n%s", err, data)
	}
}

// A sibling file can supply an actor without opting in to native rewriting.
func TestNativeSiblingActor(t *testing.T) {
	const actor = `package box
import st "github.com/loov/schedtest"
var shared Box
var worker = func(a *st.Actor) { shared.Add(1) }
`
	const setup = `package box
import ("testing"; st "github.com/loov/schedtest")
//schedtest:native
func TestX(t *testing.T) {
 st.Search(t, func(r *st.Run) {
   r.Go(worker)
   r.Go(func(a *st.Actor){shared.Add(2)})
 }, st.Options{})
}
`
	for _, tc := range []struct{ name, code, want string }{
		{"unmarked", actor, "may run Box.Add"},
		{"alias", strings.Replace(actor, "var worker =", "var worker = alias\nvar alias =", 1), "may run Box.Add"},
		{"marked", "//schedtest:native\n" + actor, ""},
		{"ordinary", strings.Replace(actor, "shared.Add(1)", "", 1), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edits := map[string][]byte{}
			_, err := Options{rewritten: edits}.build([]input{{"box.go", []byte(overlayBox)}, {"setup_test.go", []byte(tc.code)}, {"box_test.go", []byte(setup)}}, "")
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got %v, want %q", err, tc.want)
				}
			} else if err != nil {
				t.Fatal(err)
			} else if tc.name == "marked" && !strings.Contains(string(edits["setup_test.go"]), ".Enter(") {
				t.Fatal("missing actor step")
			}
		})
	}
}

// An imported call can invoke an interface method or return a local
// callback even when none of the arguments is itself a function.
func TestNativeReturnedCallback(t *testing.T) {
	for _, tt := range []struct {
		name, setup, expr string
		safe              bool
	}{
		{"slice", "", "f := other.First([]func(int) int{b.Add}); f(2)", false},
		{"pointer", "", "f := other.Get(&other.Holder{Fn:b.Add}); f(2)", false},
		{"receiver", "", "f := other.Holder{Fn:b.Add}.Read(); f(2)", false},
		{"global", "other.Store(b.Add)", "f := other.Load(); f(2)", false},
		{"variadic", "", "other.All(b)", false},
		{"spread", "", "other.All([]other.Adder{b}...)", false},
		{"omitted", "", "other.All()", true},
		{"tuple", "pair:=func()(int,other.Adder){return 1,b}", "other.More(pair())", false},
		{"fixed only", "", "other.More(1)", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			overlayModule(t, map[string]string{
				"box.go": overlayBox,
				"other/other.go": `package other
type Adder interface{ Add(int) int }
func All(xs ...Adder) { for _, x := range xs { x.Add(1) } }
func More(_ int,xs ...Adder){ All(xs...) }
type Holder struct{ Fn func(int) int }
func (h Holder) Read() func(int) int { return h.Fn }
func Get(h *Holder) func(int) int { return h.Fn }
func First[T any](xs []T) T { return xs[0] }
var saved func(int) int
func Store(f func(int) int) { saved = f }
func Load() func(int) int { return saved }
`,
				"box_test.go": `package box
import ("testing";"example.test/overlay/other";st "github.com/loov/schedtest")
//schedtest:native
func TestX(t *testing.T) {
	st.Search(t, func(r *st.Run) {
		b := new(Box)
		` + tt.setup + `
		r.Go(func(a *st.Actor){ b.Add(1); ` + tt.expr + ` })
	},st.Options{})
}
`,
			})
			_, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), false)
			if tt.safe {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "may run Box.Add") {
				t.Fatalf("got %v, want an unwrapped Box.Add call", err)
			}
		})
	}
}

func TestOverlayBlockShadow(t *testing.T) {
	for _, stmt := range []string{"x[j]=1", "x[j]++"} {
		t.Run(stmt, func(t *testing.T) {
			overlayModule(t, map[string]string{"box_test.go": `package box
import "github.com/loov/schedtest"
type uint64 = uint8
func model(s *schedtest.Scenario) {
	s.Go("act",func(a *schedtest.Actor){
		x:=make([]int,1,257)
		j:=a.Choose("j",2)
		if j==1 {j=256}
		` + stmt + `
	})
}
`})
			// A narrowing cast in the generated bounds check allows the
			// write at index 256 even though the length is one.
			if _, err := BuildOverlay(gosource.Build{}, ".", t.TempDir(), true); err == nil || !strings.Contains(err.Error(), "uint64 shadows") {
				t.Fatalf("want shadow diagnostic, got %v", err)
			}
		})
	}
}

// The native gate belongs to the actor even if its parameter later changes.
func TestNativeActorCapture(t *testing.T) {
	overlayModule(t, map[string]string{
		"number/number.go": "package _sched_Actor\nconst One=1\n",
		"box.go":           overlayBox,
		"box_test.go": `package box
import ("testing"; st "github.com/loov/schedtest"; "example.test/overlay/number")
func clearPtr[T any](p **T){ *p=nil }
//schedtest:native
func TestActor(t *testing.T){
 for name, run := range map[string]func(*Box) func(*st.Actor){
  "direct":func(b *Box) func(*st.Actor){return func(a *st.Actor){b.Add(_sched_Actor.One); a=nil; b.Add(2)}},
  "deferred":func(b *Box) func(*st.Actor){return func(a *st.Actor){b.Add(1); defer b.Add(2); a=nil}},
  "address":func(b *Box) func(*st.Actor){return func(a *st.Actor){_schedActor:=&a; clearPtr(_schedActor); b.Add(3)}},
 } {
  t.Run(name,func(t *testing.T){
   var b *Box
   st.Search(t,func(r *st.Run){
    b=new(Box)
    r.Go(run(b))
   },st.Options{})
   if b.n!=3 {t.Fatalf("sum = %d",b.n)}
  })
 }
}
`,
	})
	if out, err := exec.Command("go", "test", "-count=1", ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if out, err := testOverlay(t); err != nil {
		t.Fatal(err, out)
	}
}

// A blocked native call keeps its encoded arguments but loses its gate PC.
// Two continuations can share the same logical source location.
func TestNativeBlockedContinuations(t *testing.T) {
	for _, line := range []string{"", "//line same.go:1"} {
		t.Run(line, func(t *testing.T) {
			overlayModule(t, map[string]string{
				"box.go": `package box
type Box struct{ ch chan int; waiting bool }
func (b *Box) Wait() bool { b.waiting=true; _,ok:=<-b.ch; return ok }
`,
				"box_test.go": `package box
import ("testing"; st "github.com/loov/schedtest")
//schedtest:native
func TestWait(t *testing.T){
 st.Search(t,func(r *st.Run){
  b:=&Box{ch:make(chan int)}
  r.Stop=func(){close(b.ch)}
  r.State=func(s *st.State){s.Bool(b.waiting)}
  r.Go(func(a *st.Actor){
` + line + `
   if a.Choose("branch",2)==0 { b.Wait(); return }; if b.Wait(){panic("second branch")}
  })
  r.Go(func(a *st.Actor){
   if a.Await("wake",func()int{if b.waiting{return 1}; return 0})>=0 { b.ch<-1 }
  })
 },st.Options{Exact:true})
}
`,
			})
			if out, err := testOverlay(t); err == nil || !strings.Contains(out, "panic: second branch") {
				t.Fatalf("want a panic after the second wait, got %v\n%s", err, out)
			}
		})
	}
}
