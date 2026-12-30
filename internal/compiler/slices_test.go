package compiler

import (
	"go/constant"
	"go/types"
	"testing"

	"golang.org/x/tools/go/ssa"
)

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
