package compiler

import (
	"bytes"
	"strings"
	"testing"
)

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
// predeclared identifier is rejected, since generated code calls built-ins by
// name.
func TestShadowedBuiltin(t *testing.T) {
	_, err := compile("actor.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type World struct{ Count int }
 func max(xs ...float64) float64 { return 0 }
 //schedtest:actor
 func Run(a *schedtest.Actor,w *World){
 a.Step("start")
 w.Count++
 }
 `))
	if err == nil || !strings.Contains(err.Error(), "actor.go:4:7: package-level max shadows") {
		t.Fatal(err)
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
