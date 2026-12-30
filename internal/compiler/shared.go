package compiler

import (
	"go/token"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// A shared helper must be independent of call-site specialization.
// A recursive helper may dereference a parameter if every call passes
// a tracked element address, including when a self call swaps parameters.
func shareableFrame(fn *ssa.Function, args map[ssa.Value]ssa.Value, cells results) bool {
	if len(fn.FreeVars) != 0 || len(fn.Params) == 0 {
		return false
	}
	pointers := false
	for _, v := range fn.Params[1:] {
		if elementPointer(v.Type()) && indexedAddress(args[v]) {
			pointers = true
		} else if !scalar(v.Type()) {
			return false
		}
	}
	parameter := func(v ssa.Value) bool {
		arg, ok := v.(*ssa.Parameter)
		return ok && elementPointer(arg.Type()) && slices.Contains(fn.Params[1:], arg)
	}
	address := func(v ssa.Value) bool {
		if !elementPointer(v.Type()) {
			return false
		}
		if part, ok := v.(*ssa.Extract); ok {
			v = part.Tuple
		}
		call, ok := v.(*ssa.Call)
		return parameter(v) || ok && call.Call.Value == fn
	}
	results := fn.Signature.Results()
	for v := range results.Variables() {
		if !scalar(v.Type()) && !(pointers && elementPointer(v.Type())) {
			return false
		}
	}
	// A deferred closure can spill the actor parameter to a cell.
	// Only an immutable spill still denotes the original actor.
	actorCell := func(v ssa.Value) bool {
		cell, ok := v.(*ssa.Alloc)
		if !ok || len(cells) == 0 {
			return false
		}
		init := cellInit(cell)
		return init != nil && init.Val == fn.Params[0]
	}
	actor := func(v ssa.Value) bool {
		load, ok := v.(*ssa.UnOp)
		return v == fn.Params[0] || ok && load.Op == token.MUL && actorCell(load.X)
	}
	// resultCells and bindResultDefer check each private cell and
	// deferred body during expansion. These entry operations disappear
	// before emission, including on the specialized leaf edge.
	metadata := func(ins ssa.Instruction) bool {
		if len(cells) == 0 {
			return false
		}
		switch x := ins.(type) {
		case *ssa.Alloc:
			return cells[x] != nil || actorCell(x)
		case *ssa.Store:
			return actorCell(x.Addr)
		case *ssa.MakeClosure:
			d, ok := onlyUser(x).(*ssa.Defer)
			return ok && d.Call.Value == x
		case *ssa.Defer:
			_, ok := x.Call.Value.(*ssa.MakeClosure)
			return ok && x.Block() == fn.Blocks[0]
		}
		return false
	}
	pause, recursive := false, false
	for _, block := range fn.Blocks {
		for _, ins := range block.Instrs {
			if metadata(ins) {
				continue
			}
			switch x := ins.(type) {
			case *ssa.RunDefers:
				if len(cells) == 0 {
					return false
				}
				pause = true
			case *ssa.DebugRef, *ssa.BinOp, *ssa.Convert, *ssa.Phi, *ssa.If, *ssa.Jump:
			case *ssa.Return:
				for _, v := range x.Results {
					if elementPointer(v.Type()) && !address(v) {
						return false
					}
				}
			case *ssa.UnOp:
				if x.Op != token.MUL || !address(x.X) && cells[x.X] == nil && !actorCell(x.X) {
					return false
				}
			case *ssa.Store:
				if !address(x.Addr) && cells[x.Addr] == nil {
					return false
				}
			case *ssa.Extract:
				if call, ok := x.Tuple.(*ssa.Call); !ok || call.Call.Value != fn {
					return false
				}
			case *ssa.Call:
				if len(x.Call.Args) == 0 || !actor(x.Call.Args[0]) {
					return false
				}
				if x.Call.Value == fn {
					for i, arg := range x.Call.Args {
						if elementPointer(fn.Params[i].Type()) && !parameter(arg) {
							return false
						}
					}
					recursive = true
					continue
				}
				if !method(x, x.Call.Args[0], "Step") && !method(x, x.Call.Args[0], "Choose") {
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
	// countdown moves the base case's prefix into its caller. Only
	// the depth comparison may run there as well as on shared entry.
	if recursive {
		entry := fn.Blocks[0].Instrs
		guard, ok := entry[len(entry)-1].(*ssa.If)
		if !ok {
			return false
		}
		for _, ins := range entry[:len(entry)-1] {
			if metadata(ins) {
				continue
			}
			switch x := ins.(type) {
			case *ssa.DebugRef:
			case *ssa.BinOp:
				if x != guard.Cond {
					return false
				}
			default:
				return false
			}
		}
	}
	return pause && (recursive || !pointers)
}

func (p *expansion) frameCall(call *ssa.Call, g *invocation, remaining int, args map[ssa.Value]ssa.Value, cells results, emit func(ssa.Instruction), returns func(*ssa.Return) []ssa.Value) []ssa.Value {
	fn := p.e.frame
	c := &continuation{parent: p.frameParent, self: p.recursive[call].site, limit: remaining}
	var params []*returnSlot
	if g.recovery == nil && len(call.Call.Args) > 0 && p.actors[call.Call.Args[0]] && shareableFrame(fn, args, cells) {
		// Treat parameter binding like a phi on the edge into the
		// helper. Even a literal must not specialize the shared body.
		for _, param := range fn.Params[1:] {
			slot := &returnSlot{Value: param, inputs: []ssa.Value{args[param]}}
			if param == g.countdown {
				c.countdown = slot
			}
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
	// Expansion records children first. Bind each formal to its
	// caller's backing even if the calls keep separate bodies.
	for _, c := range slices.Backward(b.calls) {
		for _, slot := range b.merges[c.entry] {
			if elementPointer(slot.Type()) {
				l.refs[slot] = l.refs[slot.inputs[0]]
			}
		}
	}
	// An implicit panic can unwind a different stack at each call.
	if len(b.calls) < 2 || len(b.comm) != 0 || len(b.faults) != 0 {
		return
	}
	for _, c := range b.calls {
		if c.blocks == nil {
			return
		}
	}
	for _, c := range b.calls {
		if c.parent != nil {
			b.shareRecursion(l)
			return
		}
	}
	if len(l.refs) != 0 || len(l.alloc) != 0 {
		return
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
	target := b.calls[0]
	if b.stack != nil {
		b.stack.push(e, b, c)
		target = b.stack.outer
	} else {
		e.line("caller=@caller%sSSA{PC:%d,", b.suffix, c.landing.Index)
		for _, v := range c.saved {
			e.line("%s:%s,", b.names[v], arg(v))
		}
		e.line("}")
	}
	if b.shared == nil {
		return
	}
	// A recursive call can permute the current parameters.
	var dst, src []string
	for i, slot := range b.merges[c.entry] {
		d, s := b.layout.move(b.merges[target.entry][i], slot.inputs[0], arg)
		dst = append(dst, d)
		src = append(src, s)
	}
	if len(dst) > 0 {
		e.line("%s=%s", strings.Join(dst, ","), strings.Join(src, ","))
	}
	e.line("goto B%d", target.entry.Index)
}
