package ssac

import "golang.org/x/tools/go/ssa"

// A shared helper must be independent of call-site specialization.
// Keep memory operations, closures and nested calls on the per-site path.
func scalarFrame(fn *ssa.Function) bool {
	if len(fn.FreeVars) != 0 || len(fn.Params) == 0 {
		return false
	}
	for _, v := range fn.Params[1:] {
		if !scalar(v.Type()) {
			return false
		}
	}
	for v := range fn.Signature.Results().Variables() {
		if !scalar(v.Type()) {
			return false
		}
	}
	pause := false
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			switch x := ins.(type) {
			case *ssa.DebugRef, *ssa.BinOp, *ssa.Convert, *ssa.Phi, *ssa.If, *ssa.Jump, *ssa.Return:
			case *ssa.Call:
				if !method(x, fn.Params[0], "Step") && !method(x, fn.Params[0], "Choose") {
					return false
				}
				if _, ok := x.Call.Args[1].(*ssa.Const); !ok {
					return false
				}
				pause = true
			default:
				return false
			}
		}
	}
	return pause
}

func (p *expansion) frameCall(call *ssa.Call, g *invocation, args map[ssa.Value]ssa.Value, emit func(ssa.Instruction), returns func(*ssa.Return) []ssa.Value) []ssa.Value {
	fn := p.e.frame
	c := &continuation{parent: p.frameParent}
	var params []*returnSlot
	if scalarFrame(fn) && p.actors[call.Call.Args[0]] {
		// Treat parameter binding like a phi on the edge into the
		// helper. Even a literal must not specialize the shared body.
		for _, param := range fn.Params[1:] {
			slot := &returnSlot{Value: param, inputs: []ssa.Value{args[param]}}
			args[param] = slot
			params = append(params, slot)
		}
		c.blocks = g.first
	}
	p.frameParent = c
	results := p.branch(call, g, emit, returns)
	p.frameParent = c.parent
	c.entry, c.landing = g.first[g.blocks[0]], p.block
	p.merges[c.entry] = params
	p.calls = append(p.calls, c)
	return results
}

// Keep each path for liveness, instruction budgets and effect analysis.
// Emit just the first copy. Match blocks by their original SSA identity.
func (b *body) shareCalls(l *layout) {
	if len(b.calls) < 2 || len(l.refs) != 0 || len(l.alloc) != 0 || len(b.comm) != 0 {
		return
	}
	for _, c := range b.calls {
		if c.blocks == nil {
			return
		}
	}
	b.shared = make(map[*ssa.BasicBlock]*ssa.BasicBlock)
	for _, c := range b.calls[1:] {
		for original, block := range c.blocks {
			b.shared[block] = b.calls[0].blocks[original]
		}
	}
}

// A shared suspension can return to any of the landing blocks. Save
// only the current caller's registers, even when a different call has
// more live values of the same type.
func (e *emitter) enterCall(b *body, c *continuation, arg func(ssa.Value) string) {
	e.line("caller=caller%sSSA{PC:%d,", b.suffix, c.landing.Index)
	for _, v := range c.saved {
		e.line("%s:%s,", b.names[v], arg(v))
	}
	e.line("}")
	if b.shared == nil {
		return
	}
	for i, slot := range b.merges[c.entry] {
		e.line("%s=%s", arg(b.merges[b.calls[0].entry][i]), arg(slot.inputs[0]))
	}
	e.line("goto B%d", b.calls[0].entry.Index)
}
