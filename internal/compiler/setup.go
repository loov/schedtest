package compiler

import (
	"go/constant"
	"go/token"
	"go/types"
	"runtime"

	"golang.org/x/tools/go/ssa"
)

func namedIndex(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && types.Identical(n.Underlying(), types.Typ[types.Int])
}

func integer(t types.Type) bool {
	b, ok := t.(*types.Basic)
	return ok && b.Info()&types.IsInteger != 0
}

// SetupConstant converts an untyped result to its Go width. Truncate
// after each operation, before testing a branch or using an array index.
func SetupConstant(v constant.Value, t types.Type) *ssa.Const {
	if integer(t) || namedIndex(t) {
		bits := uint(types.SizesFor("gc", runtime.GOARCH).Sizeof(t)) * 8
		modulus := constant.Shift(constant.MakeInt64(1), token.SHL, bits)
		mask := constant.BinaryOp(modulus, token.SUB, constant.MakeInt64(1))
		v = constant.BinaryOp(v, token.AND, mask)
		if t.Underlying().(*types.Basic).Info()&types.IsUnsigned == 0 && constant.BitLen(v) == int(bits) {
			v = constant.BinaryOp(v, token.SUB, modulus)
		}
	}
	return ssa.NewConst(v, t)
}
