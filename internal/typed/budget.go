package typed

import (
	codegen "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

const instructionLimit = 1 << 20

// Bound the cost of the entire invocation, including every branch,
// callee and return. The proven stack bound limits recursive calls,
// but each sibling still contributes the full cost of its subtree.
func (c *compiler) needsMeter() bool {
	if c.depth == c.limit {
		return true
	}
	type frame struct {
		fn    *ssa.Function
		depth int
	}
	costs := map[frame]int{}
	var cost func(*ssa.Function, int) int
	cost = func(fn *ssa.Function, depth int) int {
		if depth > c.depth {
			return 0
		}
		key := frame{fn, depth}
		if n, ok := costs[key]; ok {
			return n
		}
		n := 1
		for _, b := range fn.Blocks {
			for _, ins := range c.code(b) {
				n++
				if call, ok := ins.(*ssa.Call); ok {
					if _, direct := c.direct[call]; direct {
						n += leafCost(c.callee(call))
					} else if c.pc[call] != 0 && !c.gates[call] {
						longest := 0
						for _, child := range c.targets(call) {
							longest = max(longest, cost(child, depth+1))
						}
						n += longest
					}
				}
				if n >= instructionLimit {
					costs[key] = instructionLimit
					return instructionLimit
				}
			}
		}
		costs[key] = c.loopCost(fn, n)
		return costs[key]
	}
	for fn := range c.actors {
		if cost(fn, 0) >= instructionLimit {
			return true
		}
	}
	return false
}

// Removing the DFS back edges leaves an acyclic graph. Each back
// edge needs an induction proof. Multiplying the whole body by every
// bound overcounts disjoint loops but also covers nested ones.
func (c *compiler) loopCost(fn *ssa.Function, cost int) int {
	backEdges(fn, func(b, next *ssa.BasicBlock) {
		limit := codegen.LoopLimit(b, next)
		n := c.bound(limit, -1)
		// A conditional fold can have two back edges with the same
		// increment. Bound both by the full column length.
		if n < 0 && c.lanes != nil {
			if addr := codegen.LaneRangeIndex(fn, c.code); addr != nil && fn.Blocks[0].Succs[0] == next {
				if v := c.cells[addr.X]; v != nil && v.array && v.length == nil {
					n = len(v.members)
				}
			}
		}
		if n < 0 || n >= instructionLimit || cost > instructionLimit/(n+2) {
			cost = instructionLimit
			return
		}
		cost *= n + 2
	})
	return cost
}

func backEdges(fn *ssa.Function, edge func(tail, head *ssa.BasicBlock)) {
	seen := make([]bool, len(fn.Blocks))
	active := make([]bool, len(fn.Blocks))
	var visit func(*ssa.BasicBlock)
	visit = func(b *ssa.BasicBlock) {
		seen[b.Index], active[b.Index] = true, true
		for _, next := range b.Succs {
			if !seen[next.Index] {
				visit(next)
				continue
			}
			if !active[next.Index] {
				continue
			}
			edge(b, next)
		}
		active[b.Index] = false
	}
	visit(fn.Blocks[0])
}
