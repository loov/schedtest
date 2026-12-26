package compiler

import (
	"strings"
	"testing"
)

// TestOnceFuncSchedules runs world fields bound to sync.OnceFunc, one with
// a literal and one with a method value. Each runs once, before any caller
// continues.
func TestOnceFuncSchedules(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbe(t, `package probe
 import ("sync"; "github.com/loov/schedtest")
 type World struct{ open, close func(); Opened, Closed, Used int }
 func build() *World { w := &World{open: nil, Used: 0}; w.bind(); return w }
 func (w *World) bind() {
 w.open = sync.OnceFunc(func() { w.Opened++ })
 w.close = sync.OnceFunc(w.shut)
 }
 func (w *World) shut() { w.Closed++ }
 //schedtest:actor
 func Use(a *schedtest.Actor, w *World){
 a.Step("start")
 w.open()
 if w.Opened == 1 { w.Used++ }
 a.Step("done")
 w.close()
 }
 //schedtest:scenario Once Use*2
 `, `package probe
import ("errors";"testing";"github.com/loov/schedtest")
func TestOnce(t *testing.T){
 m:=newOnce()
 done := false
 m.Check=func(s onceState)error{
 if s.World.Opened > 1 || s.World.Closed > 1 { return errors.New("ran twice") }
 if s.A0[0].PC < 0 && s.A0[1].PC < 0 {
 if s.World.Used != 2 || s.World.Closed != 1 { return errors.New("missed a call") }
 done = true
 }
 return nil
 }
 if _, err := m.Explore(schedtest.Options{}); err != nil { t.Fatal(err) }
 if !done { t.Fatal("no run finished") }
}
`)
}

// TestOnceValueSchedules runs world fields bound to sync.OnceValue and
// OnceValues. Every caller sees the results of the first call, even after
// the world changes.
func TestOnceValueSchedules(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbe(t, `package probe
 import ("sync"; "github.com/loov/schedtest")
 type World struct{ first func() int; pair func() (int, bool); Next, Seen, Bad int }
 func (w *World) bind() {
 w.first = sync.OnceValue(func() int { w.Next++; return w.Next * 10 })
 w.pair = sync.OnceValues(w.both)
 }
 func (w *World) both() (int, bool) {
 if w.Next > 0 { return w.Next, true }
 return -1, false
 }
 //schedtest:actor
 func Use(a *schedtest.Actor, w *World){
 a.Step("start")
 v := w.first()
 if v != 10 { w.Bad++ }
 a.Step("pair")
 n, ok := w.pair()
 if ok != (n > 0) { w.Bad++ }
 w.Next = 5
 w.Seen += n
 a.Step("add")
 total := 5
 total += w.first()
 if total != 15 { w.Bad++ }
 }
 //schedtest:scenario Values Use*2
 `, `package probe
import ("errors";"testing";"github.com/loov/schedtest")
func TestValues(t *testing.T){
 m:=newValues()
 done := false
 m.Check=func(s valuesState)error{
 if s.World.Bad != 0 { return errors.New("wrong result") }
 if s.A0[0].PC < 0 && s.A0[1].PC < 0 {
 if s.World.Seen != 2*s.World.pair.V { return errors.New("pair changed") }
 done = true
 }
 return nil
 }
 if _, err := m.Explore(schedtest.Options{}); err != nil { t.Fatal(err) }
 if !done { t.Fatal("no run finished") }
}
`)
}

func TestOnceFuncInterfaceField(t *testing.T) {
	_, err := compile("actor.go", []byte(`package demo
 import ("sync"; "github.com/loov/schedtest")
 type World struct{ F any }
 func (w *World) bind() { w.F = sync.OnceFunc(func(){}) }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){ a.Step("start") }
 `))
	if err == nil || !strings.Contains(err.Error(), "actor.go:4:") || !strings.Contains(err.Error(), "function field") {
		t.Fatal(err)
	}
}

// TestRejectOnceFunc checks the diagnostics for OnceFunc bindings the
// generator cannot inline. An empty want accepts the binding.
func TestRejectOnceFunc(t *testing.T) {
	const once = "type World struct{ f func() }\nfunc (w *World) bind() { w.f = sync.OnceFunc(func(){}) }\n"
	const pool = "type World struct{ f func(); Count int }\nfunc (w *World) conn() { w.Count++ }\n"
	for _, tt := range []struct{ decl, want string }{
		{pool + "func(w *World) bind(){ w.f=sync.OnceFunc(w.conn); *w=World{} }", "clears f"},
		{pool + "func bind(ws []World){ w:=&ws[0]; w.f=sync.OnceFunc(func(){w.Count++}); clear(ws) }", "clears f"},
		{pool + "type box struct{ w World }; func bind(b *box){ w:=&b.w; w.f=sync.OnceFunc(w.conn); *b=box{} }", "clears f"},
		{once + "func reset(ws *[2]World){ x:=ws; *x=[2]World{{}} }", "clears f"},
		{once + "func reset(w *World){ func(){ *w=(World{}) }() }", "clears f"},
		{once + "func reset(ch chan World){var w World; w.bind(); for w=range ch {} }", "copy of a world"},
		{once + "func reset(w *World, ch chan World) { for *w=range ch {break} }", "copy of a world"},
		{once + "type row = [2]World; func reset(x *row, f func(func(row)bool)) { for *x=range f {} }", "copy of a world"},
		{once + "func reset(ws []World, ch chan World) { func(){ for ws[0]=range ch {} }() }", "copy of a world"},
		{once + "func reset(w *World, f func(func(int,World)bool)) { for _,*w=range f {} }", "copy of a world"},
		{once + "func count(ws *[2]World) { var i int; for i=range *ws { _=i } }", ""},
		{once + "func clone(w *World) World { return ((*w)) }", "copy of a world"},
		{once + "func reset[S ~[]World](s S){ (clear)(s) }", "clears f"},
		{once + "func reset(ws []World){ for i:=range ws { clear(ws[i:]) } }", "clears f"},
		{once + "func fresh() World { return World{} }; func reset(w *World){ *w=fresh() }", "clears f"},
		{once + "func fresh() (World,int) { return World{},0 }; func reset(w *World){ *w,_=fresh() }", "clears f"},
		{once + "func reset[S ~[]*World](s S, m map[int]World){ clear(s); clear(m) }", ""},
		{once + "func clear([]World){}; func reset(ws []World){ clear(ws) }", ""},
		{once + "type box struct{ w *World }; func reset(b *box){ *b=box{} }", ""},
		{pool + "func(w *World) bind(){ *w=(World{}); w.f=sync.OnceFunc(w.conn) }", ""},
		{pool + "func fresh() World { return World{} }; func(w *World) bind(){ *w=fresh(); w.f=sync.OnceFunc(w.conn) }", ""},
		{pool + "func(w *World) bind(){ w.f=sync.OnceFunc(func(){w.Count++}); *w=World{f:nil} }", "clears f"},
		{pool + "func(w *World) bind(){ w.f=sync.OnceFunc(w.conn) }; func reset(x *World){ *x=World{Count:1} }", "clears f"},
		{pool + "func(w *World) bind(){ w.f=sync.OnceFunc(w.conn); x:=w; *x=World{} }", "clears f"},
		{pool + "func bind(ws []*World,i int){ *ws[i],i=World{},i+1; ws[i].f=sync.OnceFunc(ws[i].conn) }", "clears f"},
		{pool + "func(w *World) bind(){ *w=World{f:nil}; w.f=sync.OnceFunc(w.conn) }", ""},
		{"type World struct{ f func() int }\nfunc (w *World) bind() { w.f = sync.OnceValue[int](w.load) }\nfunc (w *World) load() int { return 1 }", ""},
		{"type World struct{ f func() (int, bool) }\nfunc (w *World) bind() { w.f = sync.OnceValues[int, bool](w.both) }\nfunc (w *World) both() (int, bool) { return 1, true }", ""},
		{"type World struct{ f func() }\nfunc (w *World) bind(f func()) { w.f = sync.OnceFunc(f) }", "OnceFunc needs a function literal or a method of the world"},
		{"type World struct{ f func() }\nfunc (w *World) bind() { w.f = sync.OnceFunc(func(){}); w.f = sync.OnceFunc(func(){}) }", "f is assigned two OnceFuncs"},
		{"type World struct{ f func() }\nfunc (w *World) bind() { w.f = sync.OnceFunc(func(){}) }\nfunc (w *World) reset() { w.f = func(){} }", "f is assigned a OnceFunc and another function"},
		{"type action func(); func (a *action) Reset(){ *a=func(){} }; type World struct{f action}; func(w *World) bind(){ w.f=sync.OnceFunc(func(){}); w.f.Reset() }", "assign f directly"},
		{"type action func(); func (a *action) Reset(){ *a=func(){} }; type World struct{f action}; func(w *World) bind(){ w.f=sync.OnceFunc(func(){}); reset:=(w.f).Reset; reset() }", "assign f directly"},
		{"type action func(); func (a action) ok()bool{return a!=nil}; type World struct{f action}; func(w *World) bind(){ w.f=sync.OnceFunc(func(){}); _=w.f.ok() }", ""},
		{once + "func pick() (func(), error) { return nil, nil }\nfunc (w *World) reset() (err error) { w.f, err = pick(); return err }", "f is assigned a OnceFunc and another function"},
		{once + "func (w *World) reset(fs []func()) { for _, w.f = range fs {} }", "f is assigned a OnceFunc and another function"},
		{once + "func build(f func()) *World { return &World{f: f} }", "f is assigned a OnceFunc and another function"},
		{once + "func build(f func()) []*World { return []*World{{f}} }", "f is assigned a OnceFunc and another function"},
		{once + "func (w *World) reset() { p := &w.f; *p = func(){} }", "assign f directly; a pointer to it may set another function"},
		{"type World struct{ f func() error }\nfunc (w *World) bind() { w.f = sync.OnceValue(func() error { return nil }) }", "OnceValue results must be integers, booleans, strings, or structs and arrays of them"},
		{"type cfg struct{ N [2]int }\ntype World struct{ f func() cfg; c cfg }\nfunc (w *World) bind() { w.f = sync.OnceValue(func() cfg { return w.c }) }", ""},
		{"type World struct{ mu sync.Mutex; f func(); Count int }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.slow) }\nfunc (w *World) slow() { w.mu.Lock(); w.Count++; w.mu.Unlock() }", "OnceFunc must finish within one step"},
		{"type World struct{ f func() (int, bool); Count int }\nfunc (w *World) bind() { w.f = sync.OnceValues(w.both) }\nfunc (w *World) both() (int, bool) { return w.pair() }\nfunc (w *World) pair() (int, bool) { return 3, true }", "return each OnceValues result as its own expression"},
		{"type World struct{ mu sync.Mutex; f func(); Count int }\nfunc (w *World) bind() { w.f = sync.OnceFunc(func() { defer w.mu.Unlock(); w.Count++ }) }", "OnceFunc cannot use defer"},
		{"type World struct{ f func(); Count int }\nfunc (w *World) bind() { w.f = sync.OnceFunc(func() { w.Count++; w.f() }) }", "OnceFunc must finish within one step"},
		// The plan has one world, so the function must use the world that
		// holds it.
		{pool + "type key *key; func link(m map[key]*World, k key) { m[k].f = sync.OnceFunc(m[*k].conn) }", "cannot tell"},
		{pool + "type key *key; func link(m map[key]*World, k key) { m[*k].f = sync.OnceFunc(m[**k].conn) }", "cannot tell"},
		{pool + "type key *key; func link(m map[*key]*World, k key) { m[&k].f = sync.OnceFunc(m[&*k].conn) }", "cannot tell"},
		{pool + "type key *key; func link(m map[*key]*World, k key) { m[&*k].f = sync.OnceFunc(m[&*(k)].conn) }", ""},
		{pool + "type key *key; func link(m map[key]*World, k key) { m[*k].f = sync.OnceFunc(m[*(k)].conn) }", ""},
		{pool + "func link(m map[any]*World) { m[int(1)].f = sync.OnceFunc(m[int64(1)].conn) }", "cannot tell"},
		{pool + "func link(m map[any]*World, i int) { m[i].f = sync.OnceFunc(m[&i].conn) }", "cannot tell"},
		{pool + "type key = int; func link(m map[any]*World) { m[1].f = sync.OnceFunc(m[key(2-1)].conn) }", ""},
		{pool + "func link(m map[int64]*World) { m[1].f = sync.OnceFunc(m[int64(1)].conn) }", ""},
		{pool + "func link(a, b *World) { a.f = sync.OnceFunc(b.conn) }", "cannot tell that b is a"},
		{pool + "func link(ws []*World) { ws[0].f = sync.OnceFunc(ws[1].conn) }", "cannot tell that ws[1] is ws[0]"},
		{pool + "func pick() *World { return &World{} }\nfunc link() { pick().f = sync.OnceFunc(pick().conn) }", "cannot tell that pick() is pick()"},
		{pool + "func link(a, b *World) { a.f = sync.OnceFunc(func() { b.Count++ }) }", "unsupported expression"},
		{pool + "type pair struct{ *World; Count int }\nfunc (p pair) link() { p.f = sync.OnceFunc(func() { p.Count++ }) }", "assign the OnceFunc through a variable that holds the world"},
		{pool + "func link(a, b *World) *World { a.f = sync.OnceFunc(func() { a.Count++ }); a = b; return a }", "a may hold another world"},
		{pool + "func link(other *World) (w, original *World) { w = &World{}; w.f = sync.OnceFunc(func(){ w.Count++ }); return other, w }", "w may hold another world"},
		{pool + "func link(other *World) (w, original *World) { w = &World{}; w.f = sync.OnceFunc(func(){ w.Count++ }); return nil, w }", "w may hold another world"},
		{pool + "func pair(a, b *World) (*World,*World) { return b,a }\nfunc link[T any](other *World) (w, original *World) { w=&World{}; w.f=sync.OnceFunc(func(){w.Count++}); return pair(w,other) }", "w may hold another world"},
		{pool + "var link = func(other *World) (original, w *World) { w=&World{}; w.f=sync.OnceFunc(func(){w.Count++}); return w,other }", "w may hold another world"},
		{pool + "var link = func() (w *World) { w=&World{}; w.f=sync.OnceFunc(func(){w.Count++}); return }", ""},
		{pool + "func link() (w *World) { w=&World{}; w.f=sync.OnceFunc(func(){w.Count++}); _=func() *World {return nil}; return (w) }", ""},
		{pool + "func link() (w, saved *World) { w=&World{}; saved=w; w.f=sync.OnceFunc(func(){w.Count++}); return nil,saved }", "w may hold another world"},
		{pool + "func link() (w, saved *World) { w=&World{}; w.f,saved=sync.OnceFunc(func(){w.Count++}),w; return nil,saved }", "w may hold another world"},
		{pool + "func link() (w, saved *World) { w=&World{}; saved,w.f=w,sync.OnceFunc(func(){w.Count++}); return nil,saved }", "w may hold another world"},
		{pool + "func link() (w, saved *World) { w=&World{}; w.f,saved=sync.OnceFunc(func(){w.Count++}),new(World); return nil,saved }", ""},
		{pool + "func link(other *World) (w *World) { if other!=nil{return other}; w=&World{}; w.f=sync.OnceFunc(func(){w.Count++}); return w }", ""},
		{pool + "func link(n int) (ws []*World) { var w *World; for range n { w = &World{}; w.f = sync.OnceFunc(func() { w.Count++ }); ws = append(ws, w) }; return ws }", "w may hold another world"},
		{pool + "var last *World\nfunc link() *World { last = &World{}; last.f = sync.OnceFunc(func() { last.Count++ }); return last }", "last may hold another world"},
		{pool + "func link(w, other *World) { p := &w; w.f = sync.OnceFunc(func(){ w.Count++ }); *p = other }", "w may hold another world"},
		{pool + "func keep[T any](p *T) func(T) { return func(t T){ *p = t } }\nfunc link(w, other *World) { set := keep(&w); w.f = sync.OnceFunc(func(){ w.Count++ }); set(other) }", "w may hold another world"},
		{pool + "func link(w, other *World) { p := &w; w.f = sync.OnceFunc(w.conn); *p = other }", ""},
		{pool + "func swap(p **World)\nfunc link(a *World) { a.f = sync.OnceFunc(func() { a.Count++ }); swap(&a) }", "a may hold another world"},
		{pool + "func link(a, b *World) { var w *World; again: if w != nil { w = b; return }; w = a; w.f = sync.OnceFunc(func() { w.Count++ }); goto again }", "w may hold another world"},
		{pool + "func (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc grow(ws []World) []World { return append(ws, World{}) }", "copy of a world whose f runs on the original"},
		{pool + "func (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc build() (w World) { w.bind(); return }", "copy of a world whose f runs on the original"},
		{pool + "func (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc run() { type peeker interface{ peek() int }; type local struct{ World }; var p peeker = &local{}; p.peek() }\nfunc (w World) peek() int { return w.Count }", "copy of a world whose f runs on the original"},
		{pool + "func (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc move(to, from []World) { (copy)(to, from) }", "copy of a world whose f runs on the original"},
		{pool + "func build() World { w := World{}; w.f = sync.OnceFunc(w.conn); return w }", "copy of a world whose f runs on the original"},
		{pool + "func (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc clone(w *World) *World { c := *w; return &c }", "copy of a world whose f runs on the original"},
		{pool + "func (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc all(ws []World) { for _, w := range ws { w.conn() } }", "copy of a world whose f runs on the original"},
		{pool + "type fixture struct{ w World }\nfunc build() fixture { p := fixture{}; p.w.f = sync.OnceFunc(p.w.conn); return p }", "copy of a world whose f runs on the original"},
		{pool + "func build() [2]World { var ws [2]World; for i := range ws { ws[i].f = sync.OnceFunc(ws[i].conn) }; return ws }", "copy of a world whose f runs on the original"},
		{pool + "func (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc (w *World) look() int { return w.peek() }", "copy of a world whose f runs on the original"},
		{pool + "func (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc (w *World) later() func() int { return w.peek }", "copy of a world whose f runs on the original"},
		{pool + "func (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc (w *World) later() func(*World) int { return (*World).peek }", "copy of a world whose f runs on the original"},
		{pool + "func (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc (w *World) look() int { return World.peek(*w) }", "copy of a world whose f runs on the original"},
		{pool + "func (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\ntype pair struct{ *World }\nfunc (w *World) look() int { return pair{w}.peek() }", "copy of a world whose f runs on the original"},
		{pool + "func (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc empty() int { return World{}.peek() + (World{Count: 1}).peek() }", ""},
		{pool + "func (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\ntype fixture struct{ World }\nfunc empty() int { return fixture{}.peek() }\nfunc later() func(World) int { return World.peek }", ""},
		{pool + "type peeker interface{ peek() int }\nfunc (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc look(p peeker) int { return p.peek() }", "copy of a world whose f runs on the original"},
		{pool + "type peeker interface{ peek() int }\nfunc (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\ntype pair struct{ *World }\nfunc look(p interface{ peeker; conn() }) func() int { return p.peek }", "copy of a world whose f runs on the original"},
		{pool + "type peeker interface{ peek() int }\nfunc (w World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\ntype other struct{}\nfunc (other) Name() string { return \"\" }\nfunc look(p interface{ Name() string }) string { return p.Name() }", ""},
		{pool + "type peeker interface{ peek() int }\nfunc (w *World) peek() int { return w.Count }\nfunc (w *World) bind() { w.f = sync.OnceFunc(w.conn) }\nfunc look(p peeker) int { return p.peek() }", ""},
		{pool + "type fixture struct{ w World }\nfunc build() *fixture { p := fixture{}; p.w.f = sync.OnceFunc(p.w.conn); return &p }", ""},
		{pool + "func build(n int) *[2]World { var ws [2]World; for i := range ws { ws[i].f = sync.OnceFunc(ws[i].conn) }; n = len(ws[n:]) + len(ws); return &ws }", ""},
		{pool + "func build() *World { w := &World{}; w.f = sync.OnceFunc(w.conn); return w }", ""},
		{pool + "func build() *World { var w World; (&w).f = sync.OnceFunc((w.conn)); return &w }", ""},
		{pool + "func build() (w *World, err error) { w = &World{Count: 1}; w.f = sync.OnceFunc(func() { w.Count++ }); if w.Count == 0 { return nil, err }; return w, nil }", ""},
		{pool + "var w World\nfunc init() { w = World{}; w.f = sync.OnceFunc(func() { w.Count++ }) }", ""},
		{pool + "func link(ws []World) { for i := range ws { ws[i].f = sync.OnceFunc(ws[i].conn) } }", ""},
		{pool + "func link(ws []*World) { for _, w := range ws { w.f = sync.OnceFunc(func() { w.Count++ }) } }", ""},
		{pool + "type pair struct{ a, b *World }\nfunc (p pair) link() { p.a.f = sync.OnceFunc((*p.a).conn) }", ""},
		{pool + "type fixture struct{ *World }\nfunc (p fixture) link() { p.f = sync.OnceFunc(p.conn) }", ""},
	} {
		_, err := compile("actor.go", []byte(`package demo
 import ("sync"; "github.com/loov/schedtest")
 `+tt.decl+`
 //schedtest:actor
 func Run(x *schedtest.Actor, w *World){
 x.Step("start")
 w.f()
 }
 `))
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%q: %v", tt.decl, err)
		}
	}
}

// TestExplainOnceFunc checks that the report accepts a OnceFunc that runs a
// method, like generation does.
func TestExplainOnceFunc(t *testing.T) {
	overlayModule(t, map[string]string{"pool.go": `package demo
 import ("sync"; "github.com/loov/schedtest")
 type World struct{ f func(); Count int }
 func (w *World) conn() { w.Count++ }
 func (w *World) bind() { w.f = sync.OnceFunc(w.conn) }
 //schedtest:actor
 func Run(a *schedtest.Actor, w *World){
 a.Step("start")
 w.f()
 }
 `})
	if report, err := (Options{}).Explain("pool.go", ""); err != nil || strings.Contains(report, "World.f") {
		t.Fatal(err, report)
	}
}

func TestExplainUnmodeledOnceFunc(t *testing.T) {
	src := []byte(`package demo
 import "sync"
 type Box struct{ mu sync.Mutex; f func() }
 func (b *Box) bind() { b.f = sync.OnceFunc(func(){}); b.f = sync.OnceFunc(func(){}) }
 func (b *Box) Put(){ b.mu.Lock(); b.mu.Unlock() }
 `)
	for _, o := range []Options{{Native: "Box"}, {State: "Box", Omit: "mu,f"}} {
		if _, err := o.compile("box.go", src); err != nil {
			t.Fatal(err)
		}
		o.report = new(strings.Builder)
		if _, err := o.compile("box.go", src); err != nil {
			t.Error(err)
		}
	}
}

func TestOnceFuncLoopVersion(t *testing.T) {
	const bind = "w.f = sync.OnceFunc(func(){w.Count++})"
	const each = "for _,w:= range []*World{a,b}"
	const post = "for w:=a; w!=nil; w=nil"
	const body = "for w,i:=a,0; i<2; i++"
	for _, tc := range []struct {
		version, loop, bind string
		reject              bool
	}{
		{"go1.21", each, bind, true},
		{"go1.22", each, bind, false},
		{"go1.21", each, "w := w; " + bind, false},
		{"go1.21", each, "w.f = sync.OnceFunc(w.inc)", false},
		{"go1.21", post, bind, true},
		{"go1.22", post, bind, false},
		{"go1.21", post, "w := w; " + bind, false},
		{"go1.21", post, "w.f = sync.OnceFunc(w.inc)", false},
		{"go1.21", body, "if i>0 {w=b}; " + bind, true},
		{"go1.22", body, "if i>0 {w=b}; " + bind, false},
		{"go1.21", body, bind, false},
	} {
		_, err := compile("actor.go", []byte(`//go:build `+tc.version+`

package example
import ("sync"; "github.com/loov/schedtest")
type World struct{ Count int; f func() }
func (w *World) inc(){ w.Count++ }
func link(a,b *World) { `+tc.loop+` { `+tc.bind+` } }
//schedtest:actor
func Work(a *schedtest.Actor,w *World){a.Step("start"); w.f()}
`))
		if tc.reject && (err == nil || !strings.Contains(err.Error(), "may hold another world")) || !tc.reject && err != nil {
			t.Errorf("%s %s %s: %v", tc.version, tc.loop, tc.bind, err)
		}
	}
}
