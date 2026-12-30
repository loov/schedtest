package schedtest

import (
	"go/types"
	"strings"
	"testing"
)

// TestDifferenceWords checks which setup words the reference comparison
// reads. Atomics and locks are structs in Go but one plain word here.
func TestDifferenceWords(t *testing.T) {
	named := func(path, name string) types.Type {
		pkg := types.NewPackage(path, path[strings.LastIndexByte(path, '/')+1:])
		return types.NewNamed(types.NewTypeName(0, pkg, name, nil), types.NewStruct(nil, nil), nil)
	}
	for _, tt := range []struct {
		typ     types.Type
		compare bool
	}{
		{types.Typ[types.Int], true},
		{named("sync/atomic", "Int64"), true},
		{named("sync/atomic", "Bool"), true},
		{named("sync", "Mutex"), true},
		{named("sync", "WaitGroup"), true},
		{named("time", "Time"), true},
		{types.NewNamed(types.NewTypeName(0, types.NewPackage("time", "time"), "Duration", nil), types.Typ[types.Int64], nil), true},
		{named("time", "Timer"), false},
		{named("sync/atomic", "Pointer"), false},
		{types.NewPointer(types.Typ[types.Int]), false},
	} {
		word := func(x int64) *image {
			return &image{modelExecution: &modelExecution{fixed: []object{{1, 1, tt.typ}}}, flat: []int64{0, x}}
		}
		if diff := word(1).difference(word(2)); (diff != "") != tt.compare {
			t.Errorf("%s: %q", tt.typ, diff)
		}
	}
	a := &image{modelExecution: &modelExecution{}, failure: "out of memory", limited: true}
	b := &image{modelExecution: &modelExecution{}}
	if diff := a.difference(b); diff != "" {
		t.Error("reference limit:", diff)
	}
	fault := &image{modelExecution: &modelExecution{}, failure: "failed"}
	violation := &image{modelExecution: &modelExecution{}, failure: "failed", violation: true}
	if b.difference(a) == "" || fault.difference(violation) == "" {
		t.Error("missed a different kind of failure")
	}
	limited := &image{modelExecution: &modelExecution{}, failure: "failed", limited: true}
	if diff := fault.difference(limited); !strings.Contains(diff, "only the optimized runner hit a limit") {
		t.Error("limit of the optimized runner:", diff)
	}
	if diff := violation.difference(fault); !strings.Contains(diff, "only the reference runner") {
		t.Error("violation of the reference runner:", diff)
	}
}

// TestDifferenceValues compares strings with runner-local IDs and setup
// times whose offsets agree but have different origins.
func TestDifferenceValues(t *testing.T) {
	pkg := types.NewPackage("time", "time")
	clock := types.NewNamed(types.NewTypeName(0, pkg, "Time", nil), types.NewStruct(nil, nil), nil)
	record := types.NewStruct([]*types.Var{
		types.NewField(0, nil, "Text", types.Typ[types.String], false),
		types.NewField(0, nil, "Ready", types.Typ[types.Bool], false),
		types.NewField(0, nil, "Clock", clock, false),
		types.NewField(0, nil, "Link", types.NewPointer(clock), false),
	}, nil)
	s := &image{modelExecution: &modelExecution{fixed: []object{{1, 8, types.NewArray(record, 2)}}, text: []string{"", "hello"}}, flat: []int64{0, 0, 0, 0, 0, 1, 1, timeEpoch + 42, 3}}
	other := &image{modelExecution: &modelExecution{text: []string{"", "bye", "hello"}}, flat: []int64{0, 0, 0, 0, 0, 2, 2, timeEpoch + 42, 6}}
	if diff := s.difference(other); diff != "" {
		t.Fatal(diff)
	}
	if n := testing.AllocsPerRun(10, func() {
		if diff := s.difference(other); diff != "" {
			t.Fatal(diff)
		}
	}); n != 0 {
		t.Errorf("matching setup words allocated %g times", n)
	}
	for i, x := range []int64{1, 0, 42} {
		addr := 5 + i
		old := other.flat[addr]
		other.flat[addr] = x
		if s.difference(other) == "" {
			t.Errorf("missed difference at %d", addr)
		}
		other.flat[addr] = old
	}
	s.values = [][]int64{nil, {-100}}
	other.values = [][]int64{nil, {-99}, {-100}}
	s.flat[7], other.flat[7] = lastTime+1, lastTime+2
	if diff := s.difference(other); diff != "" {
		t.Fatal(diff)
	}
	for _, x := range []int64{lastTime + 1, -100} {
		other.flat[7] = x
		if s.difference(other) == "" {
			t.Errorf("missed different time at %d", x)
		}
	}
}

func TestDifferenceComplex(t *testing.T) {
	for _, kind := range []types.BasicKind{types.Complex64, types.Complex128} {
		s := &image{modelExecution: &modelExecution{fixed: []object{{1, 1, types.Typ[kind]}}, values: [][]int64{nil, {1, 2}}}, flat: []int64{0, 1}}
		other := &image{modelExecution: &modelExecution{values: [][]int64{nil, {1, 3}, {1, 2}}}, flat: []int64{0, 2}}
		if diff := s.difference(other); diff != "" {
			t.Error(diff)
		}
		for _, id := range []int64{0, 1} {
			other.flat[1] = id
			if s.difference(other) == "" {
				t.Errorf("%v: missed different components at %d", kind, id)
			}
		}
	}
}

// TypeAssertionError has pointer fields in Go, but its model word is a
// runner-local ID. Different types may produce the same error text.
func TestDifferenceAssertion(t *testing.T) {
	pkg := types.NewPackage("runtime", "runtime")
	typ := types.NewNamed(types.NewTypeName(0, pkg, "TypeAssertionError", nil), types.NewStruct([]*types.Var{
		types.NewField(0, pkg, "actual", types.NewPointer(types.Typ[types.Int]), false),
	}, nil), nil)
	x := assertionPanic{concrete: types.Typ[types.Int]}
	y := assertionPanic{concrete: types.Typ[types.String]}
	s := &image{modelExecution: &modelExecution{fixed: []object{{1, 2, types.NewArray(typ, 2)}}, assertions: []assertionPanic{x}}, flat: []int64{0, 0, 1}}
	other := &image{modelExecution: &modelExecution{assertions: []assertionPanic{y, x}}, flat: []int64{0, 0, 2}}
	if diff := s.difference(other); diff != "" {
		t.Error(diff)
	}
	for _, id := range []int64{0, 1} {
		other.flat[2] = id
		if s.difference(other) == "" {
			t.Errorf("missed different assertion at ID %d", id)
		}
	}
	if name, elem := fieldAt(typ, 0); name != "" || elem != typ {
		t.Errorf("exposed runtime field %q of type %v", name, elem)
	}
}
