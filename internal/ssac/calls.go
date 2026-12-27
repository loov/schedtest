package ssac

import (
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Each static invocation gets its own basic blocks and registers. A
// continuation inside a callee therefore identifies its callers too.
// Leave the SSA graph intact. Loop proofs use its dominator tree.
type invocation struct {
	blocks      []*ssa.BasicBlock
	ordered     map[*ssa.BasicBlock][]ssa.Instruction
	loops       []backEdge
	first, last map[*ssa.BasicBlock]*ssa.BasicBlock
}

// OperandOrder supplies the model's evaluation order for calls and
// receives, plus reads that need an early and a late value to agree.
type OperandOrder func(*ssa.Function) (map[*ssa.BasicBlock][]ssa.Instruction, []ssa.Instruction)

func (g *invocation) code(b *ssa.BasicBlock) []ssa.Instruction {
	if g.ordered != nil {
		return g.ordered[b]
	}
	return b.Instrs
}

func (p *expansion) order(fn *ssa.Function, allowRecovery bool) *invocation {
	if len(fn.Blocks) == 0 {
		fail(fn, nil, "missing body")
	}
	g := &invocation{first: map[*ssa.BasicBlock]*ssa.BasicBlock{}, last: map[*ssa.BasicBlock]*ssa.BasicBlock{}}
	var checks []ssa.Instruction
	g.ordered, checks = p.e.operands(fn)
	for _, read := range checks {
		// A worker's index and column bindings are immutable. compareLane
		// also proves a private record unchanged through its comparison.
		load, ok := read.(*ssa.UnOp)
		if !ok || p.own == nil || !p.omit[load] {
			fail(fn, read, "operand needs a runtime order check")
		}
	}
	seen := map[*ssa.BasicBlock]bool{}
	var visit func(*ssa.BasicBlock)
	visit = func(block *ssa.BasicBlock) {
		seen[block] = false
		for _, next := range block.Succs {
			if done, ok := seen[next]; !ok {
				visit(next)
			} else if !done {
				g.loops = append(g.loops, backEdge{tail: block, head: next})
			}
		}
		seen[block] = true
		g.blocks = append(g.blocks, block)
	}
	visit(fn.Blocks[0])
	reachable := len(fn.Blocks)
	if allowRecovery && fn.Recover != nil && len(fn.Recover.Preds) == 0 {
		reachable--
	}
	if len(g.blocks) != reachable {
		fail(fn, nil, "unreachable block")
	}
	slices.Reverse(g.blocks)
	return g
}

func (p *expansion) start(block *ssa.BasicBlock) {
	block.Index = len(p.blocks)
	p.blocks = append(p.blocks, block)
	p.block = block
	p.startAt = len(p.code)
}

func (p *expansion) finish() {
	p.block.Instrs = p.code[p.startAt:len(p.code):len(p.code)]
}

// Reconnect the original edges only after every call has split its
// block. Predecessor order selects the corresponding phi operand.
func (p *expansion) walk(g *invocation, emit func(ssa.Instruction)) {
	for _, src := range g.blocks {
		block := &ssa.BasicBlock{}
		g.first[src] = block
		p.start(block)
		for _, ins := range g.code(src) {
			emit(ins)
		}
		p.finish()
		g.last[src] = p.block
	}
	for _, src := range g.blocks {
		// The entry edge comes from the caller, including at the
		// last level of a bounded recursive invocation.
		if src != g.blocks[0] {
			for _, pred := range src.Preds {
				g.first[src].Preds = append(g.first[src].Preds, g.last[pred])
			}
		}
		for _, succ := range src.Succs {
			g.last[src].Succs = append(g.last[src].Succs, g.first[succ])
		}
	}
	for _, edge := range g.loops {
		edge.from, edge.to = g.last[edge.tail], g.first[edge.head]
		p.loops = append(p.loops, edge)
	}
}

// Like a scalar phi, a return slot takes one input per predecessor.
// Its first operand supplies the Go type. The slot itself has a fresh
// identity even if several calls return the same operand.
type returnSlot struct {
	ssa.Value
	inputs []ssa.Value
}

func connect(from, to *ssa.BasicBlock) {
	from.Succs = append(from.Succs, to)
	to.Preds = append(to.Preds, from)
}

func (p *expansion) branch(call *ssa.Call, g *invocation, emit func(ssa.Instruction), returns func(*ssa.Return) []ssa.Value) []ssa.Value {
	caller := p.block
	p.code = append(p.code, &ssa.Jump{})
	p.finish()
	landing := &ssa.BasicBlock{}
	var slots []*returnSlot
	p.walk(g, func(ins ssa.Instruction) {
		ret, ok := ins.(*ssa.Return)
		if !ok {
			emit(ins)
			return
		}
		values := returns(ret)
		if len(landing.Preds) == 0 {
			for _, v := range values {
				slots = append(slots, &returnSlot{Value: v})
			}
		}
		for i, v := range values {
			slots[i].inputs = append(slots[i].inputs, v)
		}
		connect(p.block, landing)
		p.code = append(p.code, &ssa.Jump{})
	})
	if len(landing.Preds) == 0 {
		fail(p.fn, call, "need a returning helper")
	}
	connect(caller, g.first[g.blocks[0]])
	p.start(landing)
	p.merges[landing] = slots
	var results []ssa.Value
	for _, slot := range slots {
		results = append(results, slot)
	}
	return results
}
