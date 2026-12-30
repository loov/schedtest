package compiler

import (
	"go/constant"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

func TestSliceWord(t *testing.T) {
	for _, tc := range []struct {
		n    int
		word string
	}{{255, "uint8"}, {256, "uint16"}, {65535, "uint16"}, {65536, "int"}} {
		for _, l := range []layout{{shared: tc.n}, {refs: map[ssa.Value]origins{nil: {bound: tc.n}}}} {
			if got := word(l.limit()); got != tc.word {
				t.Errorf("limit %d: selected %s, want %s", tc.n, got, tc.word)
			}
		}
	}
}

func TestGrowthBound(t *testing.T) {
	for capacity := 0; capacity <= 32; capacity++ {
		for length := 0; length <= 64; length++ {
			largest := 0
			for c := 0; c <= capacity; c++ {
				for n := c + 1; n <= length; n++ {
					largest = max(largest, n, 2*c)
				}
			}
			if got := growthBound(capacity, length); got != largest {
				t.Fatalf("capacity %d length %d: reserved %d, want %d", capacity, length, got, largest)
			}
		}
	}
}

func TestStaticIndex(t *testing.T) {
	for _, tc := range []struct {
		value constant.Value
		typ   types.BasicKind
		want  int
		ok    bool
	}{
		{constant.MakeInt64(3), types.Int, 3, true},
		{constant.MakeFloat64(3), types.Int, 3, true},
		{constant.ToComplex(constant.MakeInt64(3)), types.Uint, 3, true},
		{constant.MakeFloat64(3.5), types.Int, 0, false},
		{constant.MakeFloat64(3), types.Float64, 0, false},
		{constant.MakeUint64(^uint64(0)), types.Uint64, 0, false},
		{constant.MakeInt64(-1), types.Int, 0, false},
	} {
		c := ssa.NewConst(tc.value, types.Typ[tc.typ])
		if got, ok := staticIndex(c); ok != tc.ok || ok && got != tc.want {
			t.Errorf("staticIndex(%s) = %d, %t", c, got, ok)
		}
	}
}

func TestIndexedArrayAlias(t *testing.T) {
	alias := func(name string, typ types.Type) types.Type {
		return types.NewAlias(types.NewTypeName(0, nil, name, nil), typ)
	}
	cell := types.Typ[types.Int]
	row := types.NewArray(cell, 3)
	grid := types.NewArray(row, 2)
	for _, typ := range []types.Type{
		types.NewPointer(grid),
		types.NewPointer(alias("Grid", grid)),
		alias("Pointer", types.NewPointer(alias("Table", grid))),
	} {
		if got := indexedArray(typ); got != grid {
			t.Errorf("%v: got %v, want %v", typ, got, grid)
		}
	}
	if got := indexedArray(alias("View", types.NewSlice(row))); got != nil {
		t.Errorf("slice of rows treated as %v", got)
	}
}
