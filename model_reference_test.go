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
		{named("time", "Timer"), false},
		{named("sync/atomic", "Pointer"), false},
		{types.NewPointer(types.Typ[types.Int]), false},
	} {
		word := func(x int64) *image {
			return &image{program: &program{fixed: 1}, flat: []int64{0, x}, objects: []object{{1, 1, tt.typ}}}
		}
		if diff := word(1).difference(word(2)); (diff != "") != tt.compare {
			t.Errorf("%s: %q", tt.typ, diff)
		}
	}
	a := &image{program: &program{}, failure: "out of memory", limited: true}
	b := &image{program: &program{}}
	if diff := a.difference(b); diff != "" {
		t.Error("reference limit:", diff)
	}
	fault := &image{program: &program{}, failure: "failed"}
	violation := &image{program: &program{}, failure: "failed", violation: true}
	if b.difference(a) == "" || fault.difference(violation) == "" {
		t.Error("missed a different kind of failure")
	}
	limited := &image{program: &program{}, failure: "failed", limited: true}
	if diff := fault.difference(limited); !strings.Contains(diff, "only the optimized runner hit a limit") {
		t.Error("limit of the optimized runner:", diff)
	}
	if diff := violation.difference(fault); !strings.Contains(diff, "only the reference runner") {
		t.Error("violation of the reference runner:", diff)
	}
}
