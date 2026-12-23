package compiler

import (
	"bytes"
	"go/types"
	"strings"
	"testing"
)

// TestReplayCacheNamedTypes checks that the replay digest cache looks at the
// field's type rather than its spelling.
func TestReplayCacheNamedTypes(t *testing.T) {
	code, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type Name string
 type World struct{ Text Name }
 //schedtest:actor
 func Rename(a *schedtest.Actor, w *World){
 a.Step("write")
 w.Text = "x"
 }
 //schedtest:scenario Pair Rename*2
 `))
	if err != nil || !bytes.Contains(code, []byte("part0.Invalidate()")) {
		t.Fatal(err, string(code))
	}
}

// TestAtomicBlankResult checks that discarding an atomic result explains what
// to do instead.
func TestAtomicBlankResult(t *testing.T) {
	_, err := compile("actors.go", []byte(`package demo
 import "github.com/loov/schedtest"
 type W struct{ Total int }
 //schedtest:atomic
 func(w *W) Read()(int,bool){return 2,true}
 //schedtest:actor
 func Run(a *schedtest.Actor,w *W){
 a.Step("start")
 n:=0
 n,_=w.Read()
 w.Total=n
 }`))
	if err == nil || !strings.Contains(err.Error(), "blank") {
		t.Fatal(err)
	}
}

// TestAllocationBounds checks the diagnostics for malformed bounded
// allocations. The type checker reports the ones that are not valid Go.
func TestAllocationBounds(t *testing.T) {
	for _, tc := range []struct{ alloc, want string }{
		{"make(chan int, 0)", "allocation bound"},
		{"make([]int, 2, -1)", "must not be negative"},
		{"make([]int)", "expects 2 or 3 arguments"},
	} {
		_, err := (Options{Tests: true}).compile("actors_test.go", []byte(`package demo
 import "github.com/loov/schedtest"
 //schedtest:scenario
 func Fill(s *schedtest.Scenario){
 values := `+tc.alloc+`
 s.Go("one",func(a *schedtest.Actor){ a.Step("x"); _ = values })
 }`))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.alloc, err, tc.want)
		}
	}
}

// countedType tracks visits to a shared subtype without timing the compiler.
type countedType struct {
	types.Type
	visits int
}

func (t *countedType) Underlying() types.Type {
	t.visits++
	return t.Type.Underlying()
}

func TestRepeatedFields(t *testing.T) {
	leaf := &countedType{Type: types.NewStruct(nil, nil)}
	var tree types.Type = leaf
	for range 10 {
		tree = types.NewStruct([]*types.Var{
			types.NewField(0, nil, "A", tree, false),
			types.NewField(0, nil, "B", tree, false),
		}, nil)
	}
	s := new(source)
	s.useLayout(tree)
	if !sharedType(tree) || holds(tree, types.NewStruct(nil, nil)) || !holds(tree, leaf.Type.(*types.Struct)) {
		t.Fatal("wrong repeated field classification")
	}
	if leaf.visits > 6 {
		t.Fatalf("visited the same leaf %d times", leaf.visits)
	}
	for _, typ := range []types.Type{tree, types.NewArray(tree, 2)} {
		leaf.visits = 0
		var b bytes.Buffer
		s.encode(&b, nil, typ, "w", "", 0, map[types.Type]bool{})
		if leaf.visits > 2 || b.Len() > 0 {
			t.Errorf("empty encoding visited the same leaf %d times, wrote %d bytes", leaf.visits, b.Len())
		}
	}
}

func TestRepeatedFieldsOmit(t *testing.T) {
	out, err := (Options{State: "World", Omit: "A.N"}).compile("state.go", []byte(`package demo
type Part struct { N int }
type World struct { A, B Part }
`))
	if err != nil || bytes.Contains(out, []byte("w.A.N")) || !bytes.Contains(out, []byte("w.B.N")) {
		t.Fatalf("wanted only B.N: %v\n%s", err, out)
	}
}

func TestControlledWorldNames(t *testing.T) {
	_, err := compile("actors.go", []byte(`package demo
import ("sync";"github.com/loov/schedtest")
type Box struct{m,n sync.Mutex;c sync.Cond}
type box struct{m,n sync.Mutex;c sync.Cond}
func(w *Box)bind(){w.c.L=&w.m}
func(w *box)bind(){w.c.L=&w.n}
//schedtest:actor
func Foo(a *schedtest.Actor,w *Box){w.m.Lock();w.c.Signal();w.m.Unlock()}
//schedtest:actor
func Bar(a *schedtest.Actor,w *box){w.n.Lock();w.c.Signal();w.n.Unlock()}
`))
	if err == nil || !strings.Contains(err.Error(), "boxControlled") {
		t.Fatal(err)
	}
}
