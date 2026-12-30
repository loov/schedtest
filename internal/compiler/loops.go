package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

type backEdge struct {
	tail, head *ssa.BasicBlock
}

// loopLimit returns the strict upper bound of a counter that advances
// once per trip across tail -> head, or nil if no such proof holds.
// The initial value can be -1. Allow one more visit for the exit test.
func loopLimit(tail, head *ssa.BasicBlock) ssa.Value {
	return (backEdge{tail: tail, head: head}).counter().limit
}

// loopIndexLimit returns the strict upper bound of a nonnegative loop
// counter where the head test guards the given use.
func loopIndexLimit(p *ssa.Phi, use *ssa.BasicBlock) ssa.Value {
	head := p.Block()
	for _, tail := range head.Preds {
		c := (backEdge{tail: tail, head: head}).counter()
		if c.test == p && c.start == 0 && c.headTest && head.Succs[0].Dominates(use) {
			return c.limit
		}
	}
	return nil
}

type loopCounter struct {
	test     ssa.Value
	limit    ssa.Value // nil unless the induction proof succeeded
	start    int
	headTest bool
}

func (edge backEdge) counter() loopCounter {
	head, tail := edge.head, edge.tail
	if len(head.Preds) != 2 || !head.Dominates(tail) {
		return loopCounter{}
	}
	back := slices.Index(head.Preds, tail)
	if back < 0 || head.Dominates(head.Preds[1-back]) {
		return loopCounter{}
	}
	for _, ins := range head.Instrs {
		p, ok := ins.(*ssa.Phi)
		if !ok {
			break
		}
		// With a strict upper bound of the counter's own type,
		// incrementing a value below it cannot wrap.
		if t, ok := p.Type().(*types.Basic); !ok || t.Info()&types.IsInteger == 0 {
			continue
		}
		init, ok := p.Edges[1-back].(*ssa.Const)
		if !ok {
			continue
		}
		start, ok := integerValue(init)
		if !ok || (start != 0 && start != -1) {
			continue
		}
		inc, ok := p.Edges[back].(*ssa.BinOp)
		if !ok || inc.Op != token.ADD || inc.X != p {
			continue
		}
		if one, ok := staticIndex(inc.Y); !ok || one != 1 {
			continue
		}
		for _, test := range []*ssa.BasicBlock{head, tail} {
			branch, ok := test.Instrs[len(test.Instrs)-1].(*ssa.If)
			if !ok {
				continue
			}
			cmp, ok := branch.Cond.(*ssa.BinOp)
			if !ok || cmp.Op != token.LSS || (cmp.X != p && cmp.X != inc) {
				continue
			}
			// A head test must guard every path to the back edge.
			// A tail test must take the back edge on true.
			next := test.Succs[0]
			if test == tail {
				if next != head || cmp.X != inc {
					continue
				}
			} else if len(next.Preds) != 1 || !next.Dominates(tail) {
				continue
			}
			return loopCounter{test: cmp.X, limit: cmp.Y, start: int(start), headTest: test != tail}
		}
	}
	return loopCounter{}
}

// contains walks back from the tail, stopping at the loop header.
func (edge backEdge) contains(target *ssa.BasicBlock) bool {
	seen := map[*ssa.BasicBlock]bool{}
	var visit func(*ssa.BasicBlock) bool
	visit = func(block *ssa.BasicBlock) bool {
		if block == target {
			return true
		}
		if block == edge.head || seen[block] {
			return false
		}
		seen[block] = true
		return slices.ContainsFunc(block.Preds, visit)
	}
	return visit(edge.tail)
}
