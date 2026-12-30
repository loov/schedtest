package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// All copies of a recursive call return to the same point in the
// shared body, even when two calls split the same original block.
type recursiveEdge struct {
	site      *ssa.Call
	remaining int
}

// The first call supplies a nonnegative depth, either a literal or
// the result of Choose. Check every recursive edge before specializing
// the last invocation. All earlier invocations keep their runtime test.
func (p *expansion) countdown(fn *ssa.Function, call *ssa.Call, g *invocation) (int, []ssa.Instruction) {
	var calls []*ssa.Call
	for _, block := range g.blocks {
		for _, ins := range block.Instrs {
			if c, ok := ins.(*ssa.Call); ok && p.e.directTarget(c) == fn {
				calls = append(calls, c)
			}
		}
	}
	if len(calls) == 0 {
		return 0, nil
	}
	const reason = "need a guarded recursive call with decreasing depth"
	reject := func() { fail(fn, calls[0], reason) }
	index, leaf, bad := Countdown(fn, calls)
	if bad != nil {
		fail(fn, bad, reason)
	}
	entry := g.blocks[0]
	branch := entry.Instrs[len(entry.Instrs)-1].(*ssa.If)
	cmp := branch.Cond.(*ssa.BinOp)
	n := fn.Params[index]
	edge, known := p.recursive[call]
	remaining := edge.remaining
	if !known {
		arg := call.Call.Args[index]
		if k, ok := staticIndex(arg); ok {
			remaining = k
		} else if c, ok := arg.(*ssa.Call); ok && p.end != 0 && p.choiceBound(c) > 0 {
			remaining = p.choiceBound(c) - 1
		} else {
			fail(p.fn, call, "need a bounded initial recursion depth")
		}
		g.countdown = n
	}
	if remaining > 0 && (!known || !p.summarizeTree(fn, g, leaf, remaining, len(calls))) {
		return remaining, nil
	}
	// The zero arm may branch again. Keep its entire subgraph, but
	// only if no path can leave it and join the recursive arm.
	g.blocks = slices.DeleteFunc(g.blocks, func(b *ssa.BasicBlock) bool { return !leaf.Dominates(b) })
	for _, block := range g.blocks {
		for _, next := range block.Succs {
			if !leaf.Dominates(next) {
				reject()
			}
		}
	}
	g.loops = slices.DeleteFunc(g.loops, func(edge backEdge) bool { return !leaf.Dominates(edge.tail) })
	p.elided[p.block]++
	prefix := entry.Instrs[:len(entry.Instrs)-1]
	// Keep any prefix effects in the caller, including a pause before
	// the depth test. Its comparison is pure and can be dropped when
	// the branch was its only use. Still charge it in enclosing loops.
	if g.ordered == nil && guardOnly(cmp, branch) {
		p.elided[p.block]++
		prefix = slices.DeleteFunc(slices.Clone(prefix), func(ins ssa.Instruction) bool { return ins == cmp })
	}
	return 0, prefix
}

func guardOnly(cmp *ssa.BinOp, branch *ssa.If) bool {
	for _, use := range *cmp.Referrers() {
		if _, debug := use.(*ssa.DebugRef); !debug && use != branch {
			return false
		}
	}
	return true
}

// Countdown checks that every self call decreases the same integer
// argument by one and is dominated by the recursive arm of the entry
// guard. Given a nonnegative argument this bounds the pending calls.
// It returns the parameter index and base case, or the offending call.
func Countdown(fn *ssa.Function, calls []*ssa.Call) (int, *ssa.BasicBlock, *ssa.Call) {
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
