package schedtest

import (
	"go/types"
	"math"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// Use the same named struct shapes on every target, including ones
// whose syscall package has no Timeval.
func TestCaseRecordLayout(t *testing.T) {
	pkg := types.NewPackage("syscall", "syscall")
	field := func(name string) *types.Var { return types.NewField(0, pkg, name, types.Typ[types.Int64], false) }
	typ := types.NewNamed(types.NewTypeName(0, pkg, "Timeval", nil), types.NewStruct([]*types.Var{field("Sec"), field("Usec")}, nil), nil)
	var layout [2]wordComparison
	comparisonLayout(layout[:], typ)
	if layout != [2]wordComparison{compareScalar, compareScalar} {
		t.Errorf("layout %v", layout)
	}
	if path, _ := fieldAt(typ, 1); path != ".Usec" {
		t.Errorf("field %q", path)
	}
	v := Executor{image: &image{modelExecution: &modelExecution{}, size: 3, flat: make([]int64, 3)}}
	v.copyInput(1, typ, reflect.ValueOf(struct{ Sec, Usec int64 }{3, 4}))
	if v.Load(1) != 3 || v.Load(2) != 4 {
		t.Fatal(v.flat)
	}
}

func TestCaseAssertionLayout(t *testing.T) {
	pkg := types.NewPackage("runtime", "runtime")
	field := types.NewField(0, pkg, "actual", types.NewPointer(types.Typ[types.Int]), false)
	typ := types.NewNamed(types.NewTypeName(0, pkg, "TypeAssertionError", nil), types.NewStruct([]*types.Var{field}, nil), nil)
	v := Executor{image: &image{modelExecution: &modelExecution{}, size: 2, flat: make([]int64, 2)}}
	v.copyInput(1, typ, reflect.ValueOf(runtime.TypeAssertionError{}))
}
func TestReadOnlyStoreFault(t *testing.T) {
	for _, m := range []mode{inContract, inInvariant} {
		v := Executor{mode: m, contract: 2, image: &image{modelExecution: &modelExecution{}, size: 2}}
		for addr := range int64(2) {
			func() {
				defer func() {
					got := recover()
					_, misused := got.(misuse)
					if addr == 0 && got != nilDereference || addr == 1 && !misused {
						t.Errorf("%v at %d: %v", m, addr, got)
					}
				}()
				v.Store(addr, 1)
			}()
		}
	}
}
func TestSnapshotLargeFailure(t *testing.T) {
	p := &modelExecution{strings: map[string]int64{}}
	p.str("")
	s := image{modelExecution: p, failure: strings.Repeat("x", maxText+1)}
	var got image
	got.decode(p, s.snapshotKey(0))
	if got.failure != s.failure {
		t.Fatal("lost panic diagnostic")
	}
	defer func() {
		if _, ok := recover().(limitation); !ok {
			t.Fatal("diagnostic bypassed program string limit")
		}
	}()
	p.str(got.failure)
}

func TestInternLimit(t *testing.T) {
	p := &modelExecution{strings: map[string]int64{}, textBytes: maxInternedText - 1}
	if p.str("x") != p.str("x") || p.textBytes != maxInternedText {
		t.Fatal("charged a duplicate string")
	}
	defer func() {
		if _, ok := recover().(limitation); !ok || len(p.strings) != 1 {
			t.Fatal("kept an over-budget string")
		}
	}()
	p.str("y")
}

func TestNaNCursor(t *testing.T) {
	nan := int64(math.Float64bits(math.NaN()))
	typ := types.Typ[types.Float64]
	v := Executor{image: &image{modelExecution: &modelExecution{}, size: 2, flat: make([]int64, 2)}}
	data := []int64{0, 7, nan, 1, nan, 2, nan, 3}
	if got := v.nextNaN(1, 0, typ, data); got != 1 || v.nan.next != 4 {
		t.Fatal(got, v.nan)
	}
	if got := v.nextNaN(1, 1, typ, data); got != 2 || v.nan.next != 6 {
		t.Fatal(got, v.nan)
	}
	v.mapWrite(1, 0, mapAll(1))
	copy(data, data[2:])
	data = data[:6]
	if got := v.nextNaN(1, 2, typ, data); got != 3 {
		t.Fatal(got)
	}
	if got := v.nextNaN(2, 0, typ, data); got != 1 {
		t.Fatal(got)
	}
}

func BenchmarkNaNRange(b *testing.B) {
	v := Executor{image: &image{modelExecution: &modelExecution{}}}
	data := make([]int64, 2048)
	for i := range 1024 {
		data[2*i] = int64(math.Float64bits(math.NaN()))
	}
	for b.Loop() {
		for n := range int64(1024) {
			v.nextNaN(1, n, types.Typ[types.Float64], data)
		}
	}
}
