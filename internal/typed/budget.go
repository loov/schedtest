package typed

import "golang.org/x/tools/go/ssa"

const instructionLimit = 1 << 20

// If the caller and all its callees are acyclic, the sum of all
// instructions on both sides of every branch is an upper bound.
// Include each callee once per call site and allow for the pop.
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
			for _, next := range b.Succs {
				// An acyclic function can also have backwards edges. Leave
				// metering on when block order doesn't prove termination.
				if next.Index <= b.Index {
					return instructionLimit
				}
			}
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
		costs[fn] = n
		return n
	}
	for fn := range c.actors {
		if cost(fn) >= instructionLimit {
			return true
		}
	}
	return false
}
