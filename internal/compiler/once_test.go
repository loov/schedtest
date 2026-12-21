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

// TestRejectOnceFunc checks the diagnostics for OnceFunc bindings the
// generator cannot inline. An empty want accepts the binding.
func TestRejectOnceFunc(t *testing.T) {
	const once = "type World struct{ f func() }\nfunc (w *World) bind() { w.f = sync.OnceFunc(func(){}) }\n"
	for _, tt := range []struct{ decl, want string }{
		{"type World struct{ f func() }\nfunc (w *World) bind(f func()) { w.f = sync.OnceFunc(f) }", "OnceFunc needs a function literal or a method of the world"},
		{"type World struct{ f func() }\nfunc (w *World) bind() { w.f = sync.OnceFunc(func(){}); w.f = sync.OnceFunc(func(){}) }", "f is assigned two OnceFuncs"},
		{"type World struct{ f func() }\nfunc (w *World) bind() { w.f = sync.OnceFunc(func(){}) }\nfunc (w *World) reset() { w.f = func(){} }", "f is assigned a OnceFunc and another function"},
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
