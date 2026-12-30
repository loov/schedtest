package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// countdown checks that every self call decreases the same integer
// argument by one and is dominated by the recursive arm of the entry
// guard. Given a nonnegative argument this bounds the pending calls.
// It returns the parameter index and base case, or the offending call.
func countdown(fn *ssa.Function, calls []*ssa.Call) (int, *ssa.BasicBlock, *ssa.Call) {
	entry := fn.Blocks[0]
	branch, ok := entry.Instrs[len(entry.Instrs)-1].(*ssa.If)
	if !ok {
		return 0, nil, calls[0]
	}
	cmp, ok := branch.Cond.(*ssa.BinOp)
	if !ok {
		return 0, nil, calls[0]
	}
	n, ok := cmp.X.(*ssa.Parameter)
	if !ok || !types.Identical(n.Type(), types.Typ[types.Int]) {
		return 0, nil, calls[0]
	}
	if zero, ok := staticIndex(cmp.Y); !ok || zero != 0 {
		return 0, nil, calls[0]
	}
	base := 0
	switch cmp.Op {
	case token.EQL, token.LEQ:
	case token.NEQ, token.GTR:
		base = 1
	default:
		return 0, nil, calls[0]
	}
	leaf, more := entry.Succs[base], entry.Succs[1-base]
	if len(leaf.Preds) != 1 || len(more.Preds) != 1 {
		return 0, nil, calls[0]
	}
	if _, ok := leaf.Instrs[0].(*ssa.Phi); ok {
		return 0, nil, calls[0]
	}
	index := slices.Index(fn.Params, n)
	if index < 0 {
		return 0, nil, calls[0]
	}
	for _, c := range calls {
		sub, ok := c.Call.Args[index].(*ssa.BinOp)
		if !ok || sub.X != n || sub.Op != token.SUB || !more.Dominates(c.Block()) {
			return 0, nil, c
		}
		if one, ok := staticIndex(sub.Y); !ok || one != 1 {
			return 0, nil, c
		}
	}

	return index, leaf, nil
}
