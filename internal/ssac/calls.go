package ssac

import (
	"go/token"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Each static invocation gets its own basic blocks and registers. A
// continuation inside a callee therefore identifies its callers too.
// Leave the SSA graph intact. Loop proofs use its dominator tree.
type invocation struct {
	blocks      []*ssa.BasicBlock
	loops       []backEdge
	first, last map[*ssa.BasicBlock]*ssa.BasicBlock
}

func order(fn *ssa.Function, allowRecovery bool) *invocation {
	if len(fn.Blocks) == 0 {
		fail(fn, nil, "missing body")
	}
	g := &invocation{first: map[*ssa.BasicBlock]*ssa.BasicBlock{}, last: map[*ssa.BasicBlock]*ssa.BasicBlock{}}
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
		for _, ins := range src.Instrs {
			emit(ins)
		}
		p.finish()
		g.last[src] = p.block
	}
	for _, src := range g.blocks {
		for _, pred := range src.Preds {
			g.first[src].Preds = append(g.first[src].Preds, g.last[pred])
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

func (p *expansion) branch(call *ssa.Call, g *invocation, emit func(ssa.Instruction), subst func(ssa.Value) ssa.Value) []ssa.Value {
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
		if len(landing.Preds) == 0 {
			for _, v := range ret.Results {
				slots = append(slots, &returnSlot{Value: v})
			}
		}
		for i, v := range ret.Results {
			slots[i].inputs = append(slots[i].inputs, subst(v))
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

// With deferred calls SSA stores results in addressable locals, then
// reloads them after RunDefers. The only supported defer is Unlock,
// which cannot recover or change a result. Require direct local loads
// and stores and forward the value assigned on each return path.
func resultCells(fn *ssa.Function) map[*ssa.Alloc]bool {
	r := fn.Recover
	if r == nil || emptyRecovery(fn) {
		return nil
	}
	n := fn.Signature.Results().Len()
	if len(r.Preds) != 0 || len(r.Instrs) != n+1 {
		fail(fn, nil, "unsupported recovery block")
	}
	ret, ok := r.Instrs[n].(*ssa.Return)
	if !ok || len(ret.Results) != n {
		fail(fn, nil, "unsupported recovery return")
	}
	cells := map[*ssa.Alloc]bool{}
	for i, v := range ret.Results {
		load, ok := r.Instrs[i].(*ssa.UnOp)
		if !ok || load.Op != token.MUL || load != v || !scalar(v.Type()) {
			fail(fn, r.Instrs[i], "need a scalar recovery result")
		}
		cell, ok := load.X.(*ssa.Alloc)
		if !ok || cell.Heap || cells[cell] {
			fail(fn, load, "need a private result cell")
		}
		for _, use := range *cell.Referrers() {
			switch x := use.(type) {
			case *ssa.DebugRef:
				continue
			case *ssa.Store:
				if x.Addr == cell {
					continue
				}
			case *ssa.UnOp:
				if x.Op == token.MUL {
					continue
				}
			}
			fail(fn, use, "escaping helper result")
		}
		cells[cell] = true
	}
	return cells
}
