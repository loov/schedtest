package compiler

import (
	"go/constant"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Each static invocation gets its own basic blocks and registers. A
// continuation inside a callee therefore identifies its callers too.
// Leave the SSA graph intact. Loop proofs use its dominator tree.
type invocation struct {
	recovery    *helperRecovery
	countdown   *ssa.Parameter // proven depth at the initial call
	blocks      []*ssa.BasicBlock
	ordered     map[*ssa.BasicBlock][]ssa.Instruction
	loops       []backEdge
	first, last map[*ssa.BasicBlock]*ssa.BasicBlock
}

// A constant guard can keep a callback with an unsupported body
// unreachable. Follow the entire path to a return before removing any
// branches. Keep instructions before each test, including side effects.
func (g *invocation) straight(args map[ssa.Value]ssa.Value) ([]ssa.Instruction, int) {
	if len(g.blocks) == 1 {
		return g.code(g.blocks[0]), 0
	}
	if len(g.loops) != 0 {
		return nil, 0
	}
	var body []ssa.Instruction
	block := g.blocks[0]
	for removed := 0; ; removed++ {
		code := g.code(block)
		if _, ok := code[0].(*ssa.Phi); ok {
			return nil, 0
		}
		last := code[len(code)-1]
		body = append(body, code[:len(code)-1]...)
		switch x := last.(type) {
		case *ssa.Return:
			return append(body, last), removed
		case *ssa.Jump:
			block = block.Succs[0]
		case *ssa.If:
			c, ok := x.Cond.(*ssa.Const)
			if !ok {
				c, ok = args[x.Cond].(*ssa.Const)
			}
			if !ok || c.Value == nil || c.Value.Kind() != constant.Bool {
				return nil, 0
			}
			if constant.BoolVal(c.Value) {
				block = block.Succs[0]
			} else {
				block = block.Succs[1]
			}
		default:
			return nil, 0
		}
	}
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
		if fn == p.fn && p.fixedMapOperand(read) {
			continue
		}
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

// A call still has a continuation in the caller's SSA when every exit
// in the callee panics. Keep that edge for phi inputs and loop proofs.
// Only the edge into the helper can execute, even across a suspension.
func (p *expansion) panicCall(g *invocation, emit func(ssa.Instruction)) {
	caller := p.block
	p.code = append(p.code, &ssa.If{Cond: ssa.NewConst(constant.MakeBool(true), types.Typ[types.Bool])})
	p.finish()
	p.walk(g, emit)
	connect(caller, g.first[g.blocks[0]])
	p.start(&ssa.BasicBlock{})
	connect(caller, p.block)
}

func (g *invocation) panics() bool {
	if len(g.loops) != 0 {
		return false
	}
	for _, block := range g.blocks {
		if len(block.Succs) == 0 {
			if _, ok := block.Instrs[len(block.Instrs)-1].(*ssa.Panic); !ok {
				return false
			}
		}
	}
	return true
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
	if g.recovery != nil {
		g.recovery.landing = landing
		if payload := g.recovery.payload; payload != nil {
			// Each read adds an input for every ordinary return. Fault
			// edges charge the unwind budget when they are discovered.
			reads, exits := len(payload.reads), len(landing.Preds)
			if exits > 0 && reads > (maxHelperWork-p.work)/exits {
				fail(p.fn, call, "helper expansion exceeds budget")
			}
			p.work += reads * exits
			for _, r := range payload.reads {
				slots = append(slots, r.slot)
			}
			for range landing.Preds {
				payload.edge(nil, nil, false, -1)
			}
		} else if g.recovery.discard == nil && len(landing.Preds) == 0 {
			// A panic may be the only return. expandDefers connects
			// its edge after finding the active recovery.
			slots = []*returnSlot{{Value: recoveryValue(true)}}
		}
	} else if len(landing.Preds) == 0 {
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
