package compiler

import (
	"go/token"

	"golang.org/x/tools/go/ssa"
)

// A checked recovery tests the builtin directly and returns without
// effects on its false branch. Check the panic branch separately.
func panicComparison(fn *ssa.Function) *ssa.BinOp {
	start := fn.Blocks[0]
	code := recoveryBody(start)
	if len(code) != 3 || len(start.Succs) != 2 {
		return nil
	}
	call, ok := code[0].(*ssa.Call)
	if !ok || !callsRecover(call) {
		return nil
	}
	cmp, ok := code[1].(*ssa.BinOp)
	if !ok || cmp.Op != token.EQL && cmp.Op != token.NEQ {
		return nil
	}
	x, y := cmp.X, cmp.Y
	if y == call {
		x, y = y, x
	}
	c, ok := y.(*ssa.Const)
	if x != call || !ok || !c.IsNil() {
		return nil
	}
	branch, ok := code[2].(*ssa.If)
	if !ok || branch.Cond != cmp {
		return nil
	}
	done := recoveryBody(start.Succs[1])
	if len(done) != 1 {
		return nil
	}
	if _, ok := done[0].(*ssa.Return); !ok {
		return nil
	}
	return cmp
}

// DeferredPanic recognizes a constant panic, optionally guarded by a
// direct comparison of recover with nil. The caller resolves the body
// and rules out configured operations before using the result.
func DeferredPanic(fn *ssa.Function) (*ssa.Panic, token.Token) {
	var block *ssa.BasicBlock
	var test token.Token
	switch len(fn.Blocks) {
	case 1:
		block = fn.Blocks[0]
	case 3:
		cmp := panicComparison(fn)
		if cmp == nil {
			return nil, 0
		}
		test, block = cmp.Op, fn.Blocks[0].Succs[0]
	default:
		return nil, 0
	}
	code := recoveryBody(block)
	if len(code) != 2 {
		return nil, 0
	}
	box, ok := code[0].(*ssa.MakeInterface)
	if !ok {
		return nil, 0
	}
	if _, literal := box.X.(*ssa.Const); !literal || !panicScalar(box.X) {
		return nil, 0
	}
	site, ok := code[1].(*ssa.Panic)
	if !ok || site.X != box {
		return nil, 0
	}
	return site, test
}
