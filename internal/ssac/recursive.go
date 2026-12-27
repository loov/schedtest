package ssac

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// The first call supplies a nonnegative depth, either a literal or
// the result of Choose. Check every recursive edge before specializing
// the last invocation. All earlier invocations keep their runtime test.
func (p *expansion) countdown(fn *ssa.Function, call *ssa.Call, g *invocation) (int, []ssa.Instruction) {
	var calls []*ssa.Call
	for _, block := range g.blocks {
		for _, ins := range block.Instrs {
			if c, ok := ins.(*ssa.Call); ok && c.Call.Value == fn {
				calls = append(calls, c)
			}
		}
	}
	if len(calls) == 0 {
		return 0, nil
	}
	reject := func() { fail(fn, calls[0], "need a guarded recursive call with decreasing depth") }
	entry := g.blocks[0]
	branch, ok := entry.Instrs[len(entry.Instrs)-1].(*ssa.If)
	if !ok {
		reject()
	}
	cmp, ok := branch.Cond.(*ssa.BinOp)
	if !ok {
		reject()
	}
	n, ok := cmp.X.(*ssa.Parameter)
	if !ok || !types.Identical(n.Type(), types.Typ[types.Int]) {
		reject()
	}
	if zero, ok := staticIndex(cmp.Y); !ok || zero != 0 {
		reject()
	}
	base := 0
	switch cmp.Op {
	case token.EQL, token.LEQ:
	case token.NEQ, token.GTR:
		base = 1
	default:
		reject()
	}
	leaf, more := entry.Succs[base], entry.Succs[1-base]
	if len(leaf.Preds) != 1 || len(more.Preds) != 1 || len(leaf.Succs) != 0 {
		reject()
	}
	if _, ok := leaf.Instrs[0].(*ssa.Phi); ok {
		reject()
	}
	if _, ok := leaf.Instrs[len(leaf.Instrs)-1].(*ssa.Return); !ok {
		reject()
	}
	index := slices.Index(fn.Params, n)
	if index < 0 {
		reject()
	}
	for _, c := range calls {
		sub, ok := c.Call.Args[index].(*ssa.BinOp)
		if !ok || sub.X != n || sub.Op != token.SUB || !more.Dominates(c.Block()) {
			reject()
		}
		if one, ok := staticIndex(sub.Y); !ok || one != 1 {
			reject()
		}
	}
	remaining, known := p.remaining[call]
	if !known {
		arg := call.Call.Args[index]
		if k, ok := staticIndex(arg); ok {
			remaining = k
		} else if c, ok := arg.(*ssa.Call); ok && p.end != 0 && method(c, p.fn.Params[0], "Choose") {
			remaining = count(p.fn, c, c.Call.Args[2]) - 1
		} else {
			fail(p.fn, call, "need a bounded initial recursion depth")
		}
	}
	if remaining > 0 {
		return remaining, nil
	}
	// At depth zero the only possible successor is the returning
	// block. Keep all entry effects, including any defers and pauses.
	p.elided[p.block]++
	return 0, slices.Concat(entry.Instrs[:len(entry.Instrs)-1], leaf.Instrs)
}
