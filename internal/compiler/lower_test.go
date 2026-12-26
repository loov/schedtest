package compiler

import (
	"bytes"
	"strings"
	"testing"
)

func TestMissingBody(t *testing.T) {
	const head = "package demo\nimport \"github.com/loov/schedtest\"\ntype World struct{ Count int }\n"
	for name, decl := range map[string]string{
		"actor":    "//schedtest:actor\nfunc Run(a *schedtest.Actor, w *World)",
		"scenario": "//schedtest:scenario\nfunc Pair(s *schedtest.Scenario)",
		"method":   "//schedtest:actor\nfunc (w *World) Put()\nvar _ *schedtest.Actor",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := compile("actor.go", []byte(head+decl))
			if err == nil || !strings.Contains(err.Error(), "actor.go:5:") || !strings.Contains(err.Error(), "function body") {
				t.Fatal(err)
			}
		})
	}
}

// TestFoldedConstants checks that constant expressions reach the generated
// code as their folded value, so float constants keep Go's exact arithmetic.
func TestFoldedConstants(t *testing.T) {
	code, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 const quarter = 0.25
 type World struct{ Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 w.Count = int(quarter*4)
 }
 `))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(code, []byte("w.Count = int(1)")) {
		t.Fatal(string(code))
	}
	// Comparing typed constants gives an untyped bool, which needs no
	// conversion.
	for _, cond := range []string{"Limit > 2", "len(w.Items) == Limit", `Name == "x"`} {
		_, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 const Limit int = 3
 const Name string = "x"
 type World struct{ Count int; Items [3]int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 if `+cond+` { w.Count++ }
 }
 `))
		if err != nil {
			t.Error(cond, err)
		}
	}
}

// TestUserUnlockMethod checks that a user method named like a mutex
// operation is not lowered as one.
func TestUserUnlockMethod(t *testing.T) {
	_, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type Flag struct{ N int }
 func (f *Flag) Unlock() { f.N++ }
 type World struct{ F Flag; Seen int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("bump")
 w.F.Unlock()
 }
 `))
	if err == nil || !strings.Contains(err.Error(), "unsupported call") {
		t.Fatal(err)
	}
}

// TestAssignedResultsEndLiveness checks that a local overwritten by an atomic
// result or a receive is not saved across the gate before the write.
func TestAssignedResultsEndLiveness(t *testing.T) {
	for _, tt := range []struct {
		src  string
		dead int
	}{{`package demo
 import "github.com/loov/schedtest"
 type World struct{ Count int }
 //schedtest:atomic
 func (w *World) get() int { return w.Count }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 x := 1
 for x > 0 {
 a.Step("one")
 x = w.get()
 a.Step("two")
 w.Count = x
 }
 }
 `, 2}, {`package demo
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Run(s *schedtest.Scenario){
 ch := make(chan int, 2)
 var seen int
 s.Go("send", func(a *schedtest.Actor){ ch <- 1; ch <- 0 })
 s.Go("recv", func(a *schedtest.Actor){
 a.Step("start")
 x := 1
 for x > 0 {
 a.Step("one")
 x = <-ch
 a.Step("two")
 seen = x
 }
 })
 s.Invariant(func() bool { return seen >= 0 })
 }
 `, 4}} {
		code, err := compile("actor.go", []byte(tt.src))
		if err != nil {
			t.Fatal(err)
		}
		// x is dead at every gate between its last read and the write.
		if bytes.Count(code, []byte("f.V0_x = 0")) != tt.dead {
			t.Error(string(code))
		}
	}
}

// TestNamedArrayField checks that indexing a field of a named array type
// lowers like an unnamed array.
func TestNamedArrayField(t *testing.T) {
	for _, body := range []string{"w.Values[n] = 1", "cell := &w.Values[n]; *cell = 1"} {
		code, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type Row [2]int
 type Buffer struct{ Values Row; Next int }
 //schedtest:actor
 func Put(a *schedtest.Actor,w *Buffer){
 a.Step("start")
 n := w.Next
 a.Step("store")
 `+body+`
 }
 //schedtest:scenario Queue Put*2
 `))
		if err != nil || !bytes.Contains(code, []byte("w.Values[")) {
			t.Error(body, err)
		}
	}
}

// TestConvertedPrimitiveArgument checks that a primitive operation accepts a
// conversion of a local, which reads no shared state.
func TestConvertedPrimitiveArgument(t *testing.T) {
	_, err := compile("actor.go", []byte(`package demo
 import ("github.com/loov/schedtest"; "sync/atomic")
 type World struct{ n atomic.Int64; d int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 d := w.d + 1
 w.n.Add(int64(d))
 }
 `))
	if err != nil {
		t.Fatal(err)
	}
}

// TestDiscardedChoose checks that a Choose whose result is unused still
// offers its variants.
func TestDiscardedChoose(t *testing.T) {
	code, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type World struct{ Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Choose("pick", 3)
 w.Count++
 }
 `))
	if err != nil || !bytes.Contains(code, []byte(`return "pick", 3`)) {
		t.Fatal(err, string(code))
	}
}

// TestShadowedBuiltin checks that a package-level declaration hiding a
// predeclared identifier is rejected in every mode when the generated code
// refers to that identifier, and accepted otherwise.
func TestShadowedBuiltin(t *testing.T) {
	for _, tt := range []struct {
		opts       Options
		decl, want string
	}{
		{Options{}, "func max(xs ...float64) float64 { return 0 }", ""},
		{Options{Tests: true}, "func max(xs ...float64) float64 { return 0 }", ""},
		{Options{}, "func panic(v any) {}", "actor.go:4:7: package-level panic shadows"},
		{Options{State: "Log"}, "func cap(v any) int { return 0 }", "actor.go:4:7: package-level cap shadows"},
	} {
		_, err := tt.opts.compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type World struct{ Count int }; type Log struct{ Items []int }
 `+tt.decl+`
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 w.Count++
 }
 `))
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%+v %s: %v", tt.opts, tt.decl, err)
		}
	}
}

// TestDeferredUnlockPairing checks that a deferred unlock must release the
// lock the actor took first.
func TestDeferredUnlockPairing(t *testing.T) {
	for _, body := range []string{"w.a.Lock(); defer w.b.Unlock()", "w.rw.RLock(); defer w.rw.Unlock()", "w.rw.Lock(); defer w.rw.RUnlock()"} {
		_, err := compile("actor.go", []byte(`package demo
 import ("github.com/loov/schedtest"; "sync")
 type World struct{ a, b sync.Mutex; rw sync.RWMutex; Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 `+body+`
 w.Count++
 }
 `))
		if err == nil || !strings.Contains(err.Error(), "deferred unlock must release the initial lock") {
			t.Error(body, err)
		}
	}
}

// TestLockSpellings checks that a lock reached through parentheses or an
// alias type lowers like the plain spelling.
func TestLockSpellings(t *testing.T) {
	for _, tt := range []struct{ decl, body string }{
		{"mu sync.Mutex", "w.mu.Lock(); defer (w.mu).Unlock()"},
		{"mu sync.Mutex", "(w.mu).Lock(); defer w.mu.Unlock()"},
		{"mu Mutex", "w.mu.Lock(); defer w.mu.Unlock()"},
		{"mu Mutex", "w.mu.Lock(); w.Count++; w.mu.Unlock()"},
	} {
		_, err := compile("actor.go", []byte(`package demo
 import ("github.com/loov/schedtest"; "sync")
 type Mutex = sync.Mutex
 type World struct{ `+tt.decl+`; Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 `+tt.body+`
 w.Count++
 }
 `))
		if err != nil {
			t.Errorf("%s %s: %v", tt.decl, tt.body, err)
		}
	}
	code, err := (Options{Native: "Box"}).compile("box.go", []byte(`package demo
 import "sync"
 type Mutex = sync.Mutex
 type Box struct{ mu Mutex; n int }
 func (b *Box) Add(){ b.mu.Lock(); defer b.mu.Unlock(); b.n++ }
 `))
	if err != nil || !bytes.Contains(code, []byte("scheduledBoxAdd")) {
		t.Error(err, string(code))
	}
}

// TestRejectLowering checks the diagnostics for actor statements the lowering
// cannot preserve.
func TestRejectLowering(t *testing.T) {
	const actor = `package demo
 import ("github.com/loov/schedtest"; "sync"; "sync/atomic")
 type World struct{ mu sync.Mutex; rw sync.RWMutex; wg sync.WaitGroup; once sync.Once; n atomic.Int64; Count int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 `
	const scenario = `package demo
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Run(s *schedtest.Scenario){
 ch := make(chan int, 1)
 var got int
 `
	for _, tt := range []struct{ head, body, want string }{
		{actor, "a.Step(\"x\"); for w.Count > 0 { a.Step(\"y\"); break }", "unsupported actor statement"},
		{actor, "a.Step(\"x\"); for w.Count > 0 { a.Step(\"y\"); continue }", "unsupported actor statement"},
		{actor, "a.Step(\"x\"); switch w.Count { case 1: w.Count++ }", "unsupported actor statement"},
		{actor, "a.Step(\"x\"); if c := w.Count; c > 0 { w.Count++ }", "if initializer unsupported"},
		{actor, "a.Step(\"x\"); w.mu.Lock(); defer w.mu.Unlock()", "deferred unlock must immediately follow the initial lock"},
		{actor, "w.mu.Lock(); w.Count++; defer w.mu.Unlock()", "deferred unlock must immediately follow the initial lock"},
		{actor, "a.Step(\"x\"); w.once.Do(func(){ a.Step(\"in\") })", "Once callback must finish within one step"},
		{actor, "a.Step(\"x\"); w.once.Do(func(){ w.mu.Lock() })", "Once callback must finish within one step"},
		{actor, "a.Step(\"x\"); w.rw.RLocker()", "unsupported RWMutex operation"},
		{actor, "a.Step(\"x\"); w.wg.Go(func(){})", "unsupported WaitGroup operation"},
		{actor, "a.Step(\"x\"); w.n.Add(int64(w.Count))", "capture the shared value in a local"},
		{actor, "a.Step(\"x\"); _ = w.Count", "unsupported expression _"},
		{actor, "a.Step(\"x\"); if w.Count > 0 { _ = w.Count }", "unsupported expression _"},
		{actor, "a.Step(\"x\"); _ = 1", "unsupported expression _"},
		{actor, "a.Step(\"x\"); c, d := 1, 2; w.Count = c + d", "use single assignments"},
		{actor, "a.Step(\"x\"); go func(){}()", "unsupported actor statement"},
		{actor, "a.Step(\"x\"); for range 3 { a.Step(\"y\") }", "unsupported actor statement"},
		{actor, "a.Step(\"x\"); w.Count = func() int { return 1 }()", "unsupported expression or untracked state"},
		{scenario, "s.Go(\"set\", func(a *schedtest.Actor){ ch <- 1; _ = got }); s.Invariant(func() bool { return got >= 0 })", "unsupported expression _"},
		{scenario, "s.Go(\"recv\", func(a *schedtest.Actor){ select { case v, ok := <-ch: if ok { got = v } } }); s.Invariant(func() bool { return got >= 0 })", "unsupported select case"},
		{scenario, "s.Go(\"send\", func(a *schedtest.Actor){ ch <- got }); s.Invariant(func() bool { return got >= 0 })", "send a literal or a previously captured local"},
		{scenario, "s.Go(\"send\", func(a *schedtest.Actor){ ch <- 1 }); s.Invariant(func() bool { return len(ch) > got })", "len of channel"},
	} {
		_, err := compile("actor.go", []byte(tt.head+tt.body+"\n}"))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", tt.body, err, tt.want)
		}
	}
}

// TestDuplicateActorNames reports actors whose frames would share a name at
// the source instead of in the generated code.
func TestDuplicateActorNames(t *testing.T) {
	const box = "type Box struct{ N int }\n"
	for _, tt := range []struct{ src, want string }{
		{box + "func (b *Box) Put(a *schedtest.Actor){ a.Step(\"x\"); b.N++ }\nfunc (b *Box) put(a *schedtest.Actor){ a.Step(\"x\"); b.N++ }\n//schedtest:scenario Fill Box.Put Box.put\n",
			"actor.go:5:15: actor Box.put generates the same boxPutFrame as the actor at actor.go:4"},
		{box + "//schedtest:actor\nfunc (b *Box) Put(a *schedtest.Actor){ a.Step(\"x\"); b.N++ }\ntype Bag struct{ N int }\n//schedtest:actor\nfunc (b *Bag) Put(a *schedtest.Actor){ a.Step(\"x\"); b.N++ }\n",
			"actor.go:8:15: actor Put generates the same putFrame as the actor at actor.go:5"},
	} {
		_, err := compile("actor.go", []byte("package demo\nimport \"github.com/loov/schedtest\"\n"+tt.src))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("got %v, want %q", err, tt.want)
		}
	}
}

func TestPanicLiteral(t *testing.T) {
	if testing.Short() {
		t.Skip("needs go test and the module cache")
	}
	runProbe(t, `package probe
import "sync"
type Box struct{ mu sync.Mutex }
func (b *Box) Check(){ b.mu.Lock(); b.mu.Unlock(); (panic)("invalid") }
//schedtest:scenario Fail Box.Check
`, `package probe
import ("testing"; "github.com/loov/schedtest")
func TestPanic(t *testing.T) {
 m:=newFail()
 if _, err:=m.Explore(schedtest.Options{}); err==nil { t.Fatal("missing copied panic") }
 var caught any
 schedtest.Search(t,func(r *schedtest.Run) {
  w:=newBoxControlled(r)
  r.Go(func(a *schedtest.Actor) {
   defer func(){ caught=recover() }()
   var f boxCheckFrame
   f.Run(a,w)
  })
 },schedtest.Options{})
 if caught!="invalid" { t.Fatal(caught) }
}
`)
}

func TestPanicRefusals(t *testing.T) {
	for _, tt := range []struct{ decl, arg, want string }{
		{"", "b.N", "expected a string literal"},
		{"func panic(string) {}", `"shadowed"`, "unsupported call"},
	} {
		_, err := compile("actor.go", []byte(`package demo
 import "sync"
 type Box struct{ mu sync.Mutex; N int }
 `+tt.decl+`
 func (b *Box) Check(){ b.mu.Lock(); b.mu.Unlock(); panic(`+tt.arg+`) }
 //schedtest:scenario Fail Box.Check
 `))
		if err == nil || !strings.Contains(err.Error(), "actor.go:5:") || !strings.Contains(err.Error(), tt.want) {
			t.Error(err)
		}
	}
}

// TestTryLockDetection checks that a try-lock on an RWMutex gives the unlocks
// of the package a step, wherever the call is and whatever else has such a
// name.
func TestTryLockDetection(t *testing.T) {
	const try = "func (w *World) try() { if w.rw.TryLock() { w.rw.Unlock() } }\n"
	const other = "type gate struct{}\nfunc (gate) TryLock() bool { return true }\nfunc other(mu *sync.Mutex) { gate{}.TryLock(); mu.TryLock() }\n"
	for _, tt := range []struct {
		name, decl string
		step       bool
	}{
		{"none", "", false},
		{"other types", other, false},
		{"write", try, true},
		{"read", "func (w *World) try() { w.rw.TryRLock() }\n", true},
		{"before other types", try + other, true},
		{"after other types", other + try, true},
		{"embedded", "type box struct{ sync.RWMutex }\nfunc try(b *box) { b.TryLock() }\n" + other, true},
	} {
		for _, body := range []string{"w.rw.Lock(); w.N++; w.rw.Unlock()", "w.rw.Lock(); defer w.rw.Unlock(); w.N++"} {
			code, err := compile("actor.go", []byte(`package demo
 import ("github.com/loov/schedtest"; "sync")
 type World struct{ rw sync.RWMutex; N int }
 `+tt.decl+`
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){ `+body+` }
 `))
			if err != nil {
				t.Fatal(tt.name, err)
			}
			if got := bytes.Contains(code, []byte(`return "rw.Unlock", 1`)); got != tt.step {
				t.Errorf("%s: %s: unlock step %v, want %v", tt.name, body, got, tt.step)
			}
		}
	}
}

// TestDeferredUnlockShapes checks that a deferred unlock which cannot get its
// step at every return is refused at its line.
func TestDeferredUnlockShapes(t *testing.T) {
	for _, tt := range []struct{ body, want string }{
		{"w.rw.Lock()\ndefer func() { w.rw.Unlock() }()", "actor.go:10:1: deferred unlock must release the initial lock"},
		{"w.rw.Lock()\nunlock := w.rw.Unlock\ndefer unlock()", "actor.go:10:1: expected a private"},
		{"w.rw.Lock()\ndefer (*sync.RWMutex).Unlock(&w.rw)", "actor.go:10:1: deferred unlock must release the initial lock"},
		{"w.rw.Lock()\ndefer w.rw.Unlock()\ndefer w.wg.Done()", "actor.go:11:1: deferred unlock must immediately follow"},
		{"w.rw.Lock()\nif w.N > 0 { defer w.rw.Unlock() }", "deferred unlock must immediately follow"},
		{"w.locked()", "only actor-level deferred unlocks"},
		{"a.Step(\"x\")\nw.once.Do(func() { w.rw.Lock(); defer w.rw.Unlock() })", "deferred unlock must immediately follow"},
		{"a.Step(\"x\")\nw.f()", "cannot use defer"},
	} {
		_, err := compile("actor.go", []byte(`package demo
 import ("github.com/loov/schedtest"; "sync")
 type World struct{ rw sync.RWMutex; wg sync.WaitGroup; once sync.Once; f func(); N int }
 func (w *World) bind() { w.f = sync.OnceFunc(func() { defer w.rw.Unlock(); w.N++ }) }
 func (w *World) locked() { w.rw.RLock(); defer w.rw.RUnlock(); w.N++ }
 func (w *World) try() { if w.rw.TryLock() { w.N++ } }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 `+tt.body+`
 }
 `))
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", tt.body, err, tt.want)
		}
	}
}

// TestIndexedPointerSpellings checks that parentheses do not change what an
// actor can do with a pointer to an array element.
func TestIndexedPointerSpellings(t *testing.T) {
	compileBody := func(body string) ([]byte, error) {
		return compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type Cell struct{ N int; In struct{ N int } }
 type World struct{ A [3]Cell; B [3]int; N int }
 //schedtest:atomic
 func (w *World) get(i int) int { return i }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 n := w.N
 `+body+`
 w.N += n
 }
 `))
	}
	for _, tt := range []struct{ plain, paren string }{
		{"e := &w.A[n]; e.N++", "e := &w.A[n]; (e).N++"},
		{"e := &w.A[n]; e.N++", "e := &w.A[n]; ((e)).N++"},
		{"e := &w.A[n]; e.In.N = e.N", "e := &w.A[n]; (e).In.N = (e.N)"},
		{"e := &w.B[n]; *e = 1", "e := &w.B[n]; *(e) = 1"},
		{"e := &w.B[n]; *e = 1", "e := (&w.B[n]); *e = 1"},
		{"e := &w.B[n]; *e = 1", "e := &(w.B[n]); *e = 1"},
		{"e := &w.B[n]; *e = 1", "e := &(w.B)[n]; (*e) = 1"},
		{"e := &w.B[n]; w.N = *e", "e := (&(w.B[(n)])); w.N = (*((e)))"},
		{"x := w.get(1); w.N = x", "x := (w.get)(1); w.N = x"},
		{"x := w.get(1); w.N = x", "x := ((w).get(1)); w.N = x"},
		{"x := 0; x = w.get(1); w.N = x", "x := 0; (x) = w.get(1); w.N = x"},
		{"w.get(1)", "(w.get(1))"},
	} {
		want, err := compileBody(tt.plain)
		if err != nil {
			t.Fatal(tt.plain, err)
		}
		if got, err := compileBody(tt.paren); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: %v\n%s", tt.paren, err, got)
		}
	}
	if _, err := compileBody("e := &w.B[n]; (e) = &w.B[0]; w.N = *e"); err == nil || !strings.Contains(err.Error(), "cannot reassign an indexed pointer") {
		t.Error(err)
	}
}

// TestPointerTargets checks that a pointer the compiler cannot store as an
// index names what it accepts.
func TestPointerTargets(t *testing.T) {
	for _, expr := range []string{"&w.T.A[1]", "&(w.T.A)[1]", "(&w.T.A[1])", "&w.Rows[0][1]", "&w.Ts[0].A[1]", "&w.T", "&w.N", "&w.A", "&n", "&T{}"} {
		_, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type T struct{ A [3]int }
 type World struct{ T T; Ts [2]T; Rows [2][3]int; A [3]int; N int }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 n := w.N
 e := `+expr+`
 w.N = n
 _ = e
 }
 `))
		if err == nil || !strings.Contains(err.Error(), "actor.go:9:") || !strings.Contains(err.Error(), "or a pointer to an element of an array field of the world") {
			t.Errorf("%s: %v", expr, err)
		}
	}
}
