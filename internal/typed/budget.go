package typed

import (
	fixed "github.com/loov/schedtest/internal/compiler"
	"golang.org/x/tools/go/ssa"
)

const instructionLimit = 1 << 20

// Bound the cost of the entire invocation, including every branch,
// callee and return. A cycle in the call graph keeps the runtime meter.
func (c *compiler) needsMeter() bool {
	costs := map[*ssa.Function]int{}
	var cost func(*ssa.Function) int
	cost = func(fn *ssa.Function) int {
		if n, ok := costs[fn]; ok {
			return n
		}
		costs[fn] = instructionLimit
		n := 1
		for _, b := range fn.Blocks {
			for _, ins := range c.code(b) {
				n++
				if call, ok := ins.(*ssa.Call); ok {
					if _, direct := c.direct[call]; direct {
						n += leafCost(call.Call.StaticCallee())
					} else if c.pc[call] != 0 && !c.gates[call] {
						n += cost(call.Call.StaticCallee())
					}
				}
				if n >= instructionLimit {
					return instructionLimit
				}
			}
		}
		costs[fn] = c.loopCost(fn, n)
		return costs[fn]
	}
	for fn := range c.actors {
		if cost(fn) >= instructionLimit {
			return true
		}
	}
	return false
}

// Removing the DFS back edges leaves an acyclic graph. Each back
// edge needs an induction proof. Multiplying the whole body by every
// bound overcounts disjoint loops but also covers nested ones.
func (c *compiler) loopCost(fn *ssa.Function, cost int) int {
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
			limit := fixed.LoopLimit(b, next)
			n := c.bound(limit, -1)
			if n < 0 || n >= instructionLimit || cost > instructionLimit/(n+2) {
				cost = instructionLimit
				return
			}
			cost *= n + 2
		}
		active[b.Index] = false
	}
	visit(fn.Blocks[0])
	return cost
}
