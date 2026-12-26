package compiler

import (
	"strings"
	"testing"
)

// TestCondLockers runs conditions bound to separate mutexes against native
// replay. A waiter on each condition must wake after its setter, under its
// own mutex.
func TestCondLockers(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbe(t, `package probe
 import ("sync"; "github.com/loov/schedtest")
 type World struct{ a, b sync.Mutex; ca, cb sync.Cond; A, B, Got int }
 func (w *World) bind() { w.ca.L = &w.a; w.cb.L = &w.b }
 //schedtest:actor
 func WaitA(x *schedtest.Actor, w *World){
 w.a.Lock()
 for w.A == 0 { w.ca.Wait() }
 w.Got++
 w.a.Unlock()
 }
 //schedtest:actor
 func SetA(x *schedtest.Actor, w *World){
 w.a.Lock()
 w.A = 1
 w.ca.Signal()
 w.a.Unlock()
 }
 //schedtest:actor
 func WaitB(x *schedtest.Actor, w *World){
 w.b.Lock()
 for w.B == 0 { w.cb.Wait() }
 w.Got++
 w.b.Unlock()
 }
 //schedtest:actor
 func SetB(x *schedtest.Actor, w *World){
 w.b.Lock()
 w.B = 1
 w.cb.Signal()
 w.b.Unlock()
 }
 //schedtest:scenario Conds WaitA SetA WaitB SetB
 `, `package probe
import ("errors";"testing";"github.com/loov/schedtest")
func TestConds(t *testing.T){
 m:=newConds()
 m.Check=func(s condsState)error{
 if s.A0[0].PC < 0 && s.World.A == 0 || s.A2[0].PC < 0 && s.World.B == 0 { return errors.New("woke early") }
 return nil
 }
 copied := m.Test(t, schedtest.Options{})
 replay := m.Replay(t, schedtest.Options{Exact: true})
 if copied.States != replay.States || copied.Runs != replay.Runs { t.Fatal(copied, replay) }
}
`)
}

// TestCondRWLockers runs conditions over an RWMutex, one through the write
// lock and one through RLocker. Both waiters must see the flag, and the
// writer must hold the lock alone when it updates it.
func TestCondRWLockers(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbe(t, `package probe
 import ("sync"; "github.com/loov/schedtest")
 type World struct{ rw sync.RWMutex; ready, seen sync.Cond; Flag, Reading, Writing int }
 type other struct{ mu sync.Mutex; c *sync.Cond }
 func (o *other) bind() { o.c.L = &o.mu }
 func build() *World { return &World{seen: sync.Cond{}} }
 func (w *World) bind() { w.ready = sync.Cond{L: &w.rw}; w.seen.L = w.rw.RLocker() }
 //schedtest:actor
 func Writer(a *schedtest.Actor, w *World){
 w.rw.Lock()
 for w.Flag == 0 { w.ready.Wait() }
 w.Writing++
 a.Step("update")
 w.Flag = 2
 w.Writing--
 w.rw.Unlock()
 }
 //schedtest:actor
 func Reader(a *schedtest.Actor, w *World){
 w.rw.RLock()
 for w.Flag == 0 { w.seen.Wait() }
 w.Reading++
 a.Step("read")
 w.Reading--
 w.rw.RUnlock()
 }
 //schedtest:actor
 func Set(a *schedtest.Actor, w *World){
 w.rw.Lock()
 w.Flag = 1
 w.ready.Signal()
 w.seen.Broadcast()
 w.rw.Unlock()
 }
 //schedtest:scenario RW Writer Reader Set
 `, `package probe
import ("errors";"testing";"github.com/loov/schedtest")
func TestRW(t *testing.T){
 m:=newRW()
 done := false
 m.Check=func(s rWState)error{
 if s.World.Writing > 0 && s.World.Reading > 0 { return errors.New("overlap") }
 if s.A0[0].PC < 0 && s.A1[0].PC < 0 && s.A2[0].PC < 0 {
 if s.World.Flag != 2 { return errors.New("writer skipped") }
 done = true
 }
 return nil
 }
 if _, err := m.Explore(schedtest.Options{}); err != nil { t.Fatal(err) }
 if !done { t.Fatal("no run finished") }
}
`)
}

// Other readers can broadcast while Signal chooses a waiter.
func TestCondConcurrentReaders(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbe(t, `package probe
import ("sync"; "github.com/loov/schedtest")
type World struct{ rw sync.RWMutex; c sync.Cond }
func (w *World) bind(){ w.c.L = w.rw.RLocker() }
//schedtest:actor
func Wait(a *schedtest.Actor, w *World){ w.rw.RLock(); w.c.Wait(); w.rw.RUnlock() }
//schedtest:actor
func Notify(a *schedtest.Actor, w *World){ w.rw.RLock(); w.c.Signal(); w.rw.RUnlock() }
//schedtest:actor
func Wake(a *schedtest.Actor, w *World){ w.rw.RLock(); w.c.Broadcast(); w.rw.RUnlock() }
//schedtest:scenario Readers Wait*2 Notify Wake
`, `package probe
import ("testing"; "github.com/loov/schedtest")
func TestReaders(t *testing.T){
 m := newReaders()
 s := m.Initial
 for _, id := range []int{0,1,2,3,0,1,2} {
  label,n := m.Offer(s,id)
  if n!=1 { t.Fatalf("actor %d at %q offers %d choices, want 1",id,label,n) }
  s = m.Resume(s,schedtest.Choice{Actor:id, Label:label})
  if label=="rw.RLock" && id==2 {
   if _,n:=m.Offer(s,id); n!=2 { t.Fatalf("want two signal choices, got %d",n) }
  }
 }
 if label,n:=m.Offer(s,2); label!="" || n!=0 { t.Fatal("signal did not finish",label,n) }
}
`)
}

// TestRejectCondLockers checks the diagnostics for conditions whose mutex
// the generator cannot name. An empty want accepts the binding.
func TestRejectCondLockers(t *testing.T) {
	const one = "type World struct{ a sync.Mutex; rw sync.RWMutex; c sync.Cond; Count int }\n"
	const rebind = "func (w *World) bind() { w.c.L = &w.a }\nfunc store[T any](p *T, v T) { *p = v }\n"
	for _, tt := range []struct{ decl, want string }{
		{"func(w *World) bind(){ w.c.L=&w.a; w.c=sync.Cond{} }", "clears c.L"},
		{one + "func(w *World) bind(){ w.c.L=w.rw.RLocker(); *w=World{} }", "clears c.L"},
		{one + rebind + "type box struct{ ws [2]World }; func reset(b *box){ *b=box{} }", "clears c.L"},
		{one + rebind + "type row []World; func reset[S row | []World](s S){ clear(s) }", "clears c.L"},
		{one + rebind + "func reset(ws *[2]World){ clear(ws[:]) }", "clears c.L"},
		{one + "func(w *World) bind(){ *w=(World{c:sync.Cond{L:&w.a}}) }", ""},
		{one + "func(w *World) bind(){ w.c.L=&w.a; *w=World{c:sync.Cond{}} }", "clears c.L"},
		{one + rebind + "func reset[C ~chan World](w *World,ch C){ for *w=range ch {} }", "copy of a world"},
		{one + rebind + "type pair struct{ W World }; func reset(x *pair, ch chan pair){ for *x=range ch {} }", "copy of a world"},
		{one + rebind + "func reset(x *World){ x.c=sync.Cond{} }", "clears c.L"},
		{"func(w *World) bind(other *World){ w.c,w=sync.Cond{},other; w.c.L=&w.a }", "clears c.L"},
		{"func(w *World) bind(){ w.c=sync.Cond{}; w.c.L=&w.a }", ""},
		{"func(w *World) bind(){ *w=World{}; w.c.L=&w.a }", ""},
		{"", "assign c.L to name its mutex"},
		{"func (w *World) bind(mu *sync.Mutex) { w.c.L = mu }", "c.L must be a mutex field of the same world"},
		{"func (w *World) bind() { w.c.L = &w.a }\nfunc (w *World) rebind() { w.c.L = &w.b }", "c.L is bound to two lockers"},
		// With one mutex, these would fall back to it.
		{one + "func (w *World) bind() { c := &w.c; c.L = &w.rw }", "assign c.L directly; a pointer to the condition"},
		{one + "func set(c *sync.Cond, l sync.Locker) { c.L = l }\nfunc (w *World) bind() { set(&w.c, &w.rw) }", "assign c.L directly; a pointer to the condition"},
		{one + "func (w *World) bind() { w.c.L = &w.a; c := &w.c; (*c).L = &w.rw }", "assign c.L directly; a pointer to the condition"},
		{one + "func (w *World) bind() { w.c = *sync.NewCond(&w.rw) }", "assign c.L directly; cannot tell"},
		{one + "func pick(w *World) (sync.Locker, error) { return &w.rw, nil }\nfunc (w *World) bind() (err error) { w.c.L, err = pick(w); return err }", "c.L must be a mutex field of the same world"},
		{one + "func pick() (sync.Cond, error) { return sync.Cond{}, nil }\nfunc (w *World) bind() (err error) { w.c, err = pick(); return err }", "assign c.L directly; cannot tell"},
		{one + "func (w *World) bind(ls []sync.Locker) { for _, w.c.L = range ls {} }", "c.L must be a mutex field of the same world"},
		{one + "func (w *World) bind() { p := &w.c.L; *p = &w.rw }", "assign c.L directly; a pointer to it"},
		{one + "func build(c sync.Cond) []*World { return []*World{{c: c}} }", "assign c.L directly; cannot tell"},
		{one + "func build(c sync.Cond) *World { return &World{c: c} }", "assign c.L directly; cannot tell"},
		{one + "func build(l sync.Locker) *World { return &World{c: sync.Cond{L: l}} }", "c.L must be a mutex field of the same world"},
		{one + "func link(a, b *World) { a.c.L = &b.a }", "c.L must be a mutex field of the same world"},
		{one + "func link(a, b *World) { a.c.L = b.rw.RLocker() }", "c.L must be a mutex field of the same world"},
		{one + "func link(a, b *World) { a.c = sync.Cond{L: &b.a} }", "c.L must be a mutex field of the same world"},
		{one + "func link(a, b *World) { a.c.L, b.c.L = &b.a, &a.a }", "c.L must be a mutex field of the same world"},
		{one + "type key *key; func link(m map[key]*World, k key) { m[k].c.L = &m[*k].a }", "c.L must be a mutex field of the same world"},
		{one + "type key *key; func link(m map[*key]*World, k key) { m[&*k].c.L = &m[&k].a }", "c.L must be a mutex field of the same world"},
		{one + "type key *key; func link(m map[key]*World, k key) { m[*k].c.L = &m[*(k)].a }", ""},
		{one + "type key int; func link(m map[any]*World) { m[key(1)].c.L = &m[1].a }", "c.L must be a mutex field of the same world"},
		{one + "func link(ws []World) { ws[0].c.L = &ws[1].a }", "c.L must be a mutex field of the same world"},
		{one + "func build(w *World) *World { return &World{c: sync.Cond{L: &w.a}} }", "c.L must be a mutex field of the same world"},
		{one + "func build(w *World) *World { w = &World{c: sync.Cond{L: &w.a}}; return w }", "c.L must be a mutex field of the same world"},
		{one + "func build() World { w := World{}; w.c.L = &w.a; return w }", "copy of a world whose c.L names the mutex of the original"},
		{one + "func (w World) held() bool { return w.a.TryLock() }\nfunc build() *World { w := &World{}; w.c.L = &w.a; w.held(); return w }", "copy of a world whose c.L names the mutex of the original"},
		{one + "type twin struct{ a sync.Mutex; rw sync.RWMutex; c sync.Cond; Count int }\nfunc (w *World) bind() { p:=(*twin)(w); p.c.L=&p.rw }", "cannot tell which mutex"},
		{one + "type twin struct{ a sync.Mutex; rw sync.RWMutex; c sync.Cond; Count int }\nfunc build(p *twin) *World { p.c.L=&p.rw; return (*World)(p) }", "cannot tell which mutex"},
		{one + "func copyWorld(w World) World {return w}", ""},
		// Any pointer to the condition can reach code that sets L.
		{one + rebind + "func (w *World) rebind() { store(&w.c, sync.Cond{L: &w.rw}) }", "assign c.L directly; a pointer to the condition"},
		{one + rebind + "func (w *World) rebind() { c := &w.c; store(&c.L, sync.Locker(&w.rw)) }", "assign c.L directly; a pointer to the condition"},
		{one + rebind + "type box struct{ *sync.Cond }\nfunc (w *World) rebind() { box{&w.c}.L = &w.rw }", "assign c.L directly; a pointer to the condition"},
		{one + rebind + "type cond sync.Cond\nfunc (w *World) rebind() { (*cond)(&w.c).L = &w.rw }", "assign c.L directly; a pointer to the condition"},
		{one + rebind + "func (w *World) rebind() { for _, c := range []*sync.Cond{&w.c} { c.L = &w.rw } }", "assign c.L directly; a pointer to the condition"},
		{one + rebind + "func clone[S ~[]World](s S) S { return append(S(nil), s...) }", "copy of a world"},
		{one + rebind + "type row []World; type rows interface{ row | []World }; func move[S rows](a, b S) { (copy)(a,b) }", "copy of a world"},
		{one + rebind + "func clone[S ~[]*World](s S) S { return append(S(nil), s...) }", ""},
		{one + rebind + "func clone[T any](p *T) *T { v := *p; return &v }\nfunc link(w *World) *World { return clone(w) }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "func link(a, b *World) { store(a, World{}) }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "type box[T any] struct{ v T }\nfunc (b *box[T]) get() T { return b.v }\nvar worlds box[World]", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "func (w *World) wait() { c := w.c; c.Wait() }", "copy of the condition c"},
		{one + rebind + "func (w *World) wait() { (*sync.Cond).Wait(&w.c) }", "assign c.L directly; a pointer to the condition"},
		{one + rebind + "func (w *World) rebind() { *w = struct{ a sync.Mutex; rw sync.RWMutex; c sync.Cond; Count int }{c: sync.Cond{L: &w.rw}} }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "type twin struct{ a sync.Mutex; rw sync.RWMutex; c sync.Cond; Count int }\nfunc (w *World) rebind() { t := (*twin)(w); t.c.L = &t.rw }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "type twin World\nfunc (w *World) rebind() { t := (*twin)(w); t.c.L = &t.rw }", "c.L is bound to two lockers"},
		{one + rebind + "func grow(ws []World) []World { return append(ws, World{}) }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "func grow(ws []World) []World { return (append)(ws, World{}) }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "func move(to, from []World) { copy(to, from) }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "func move(ws []World) *[2]World { a := [2]World(ws); return &a }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "func build() (w World) { w.bind(); return }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "func loop() { for w := (World{}); w.Count < 2; w.Count++ { w.bind() } }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "func take(ch chan World) *World { w := <-ch; return &w }", "copy of a world whose c.L names the mutex of the original"},
		{one + rebind + "func (w *World) use() { w.c.L.Lock(); l := w.c.L; l.Unlock(); f := w.c.Signal; f(); (w.c).Broadcast() }", ""},
		{one + rebind + "func all(n int) []World { ws := make([]World, n); for i := range ws { ws[i].bind() }; return ws }", ""},
		{one + rebind + "func fresh() World { return World{Count: 1} }\nfunc build() *World { w := fresh(); w.bind(); w = fresh(); return &w }", "clears c.L"},
		{one + rebind + "func fresh() World { return World{Count: 1} }\nfunc build() *World { w := fresh(); w.bind(); return &w }", ""},
		{one + rebind + "type twin struct{ a sync.Mutex; rw sync.RWMutex; c sync.Cond; Count int }\nfunc (t *twin) put() { t.a.Lock(); t.Count++; t.a.Unlock() }\nvar t = &twin{Count: 1}", ""},
		{one + rebind + "var last atomic.Pointer[World]\nfunc keep[T any](p T) T { return p }\nfunc (w *World) save() { last.Store(keep(w)) }", ""},
		{one + "func link(w *World) { *w = World{c: sync.Cond{L: &w.a}} }", ""},
		{one + "func link(ws []World) { for i := range ws { ws[i].c.L = &ws[i].a } }", ""},
		{one + "func build() *World { var w World; w.c = sync.Cond{L: &w.a}; return &w }", ""},
		{one + "func build() (w *World) { w = &World{}; d := w; d.c.L = d.rw.RLocker(); return w }", ""},
	} {
		if !strings.HasPrefix(tt.decl, one) {
			tt.decl = "type World struct{ a, b sync.Mutex; c sync.Cond; Count int }\n" + tt.decl
		}
		_, err := compile("actor.go", []byte(`package demo
 import ("sync"; "sync/atomic"; "github.com/loov/schedtest")
 var _ atomic.Bool
 `+tt.decl+`
 //schedtest:actor
 func Run(x *schedtest.Actor, w *World){
 w.a.Lock()
 w.c.Signal()
 w.a.Unlock()
 }
 `))
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%q: %v", tt.decl, err)
		}
	}
}

func TestShadowedSync(t *testing.T) {
	out, err := compile("actor.go", []byte(`package demo
import (sy "sync";"github.com/loov/schedtest")
var sync int
type lock = sy.Mutex
type World struct{mu lock;c sy.Cond}
//schedtest:actor
func Foo(a *schedtest.Actor,w *World){w.mu.Lock();w.c.Signal();w.mu.Unlock()}
//schedtest:scenario Signal Foo
`))
	if err != nil || !strings.Contains(string(out), "w.c = w.mu.NewCond") {
		t.Fatal(err, string(out))
	}
}
