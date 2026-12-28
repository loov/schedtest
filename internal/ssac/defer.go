package ssac

import (
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// A direct panic helper registered immediately before RunDefers
// executes first. Calling it here preserves the order of earlier
// registrations and avoids a conditional stack at the return block.
func terminalPanic(d *ssa.Defer) bool {
	fn, ok := d.Call.Value.(*ssa.Function)
	if !ok || len(d.Call.Args) != 0 || len(fn.Blocks) != 1 || fn.Signature.Results().Len() != 0 {
		return false
	}
	body := fn.Blocks[0].Instrs
	if _, ok := body[len(body)-1].(*ssa.Panic); !ok {
		return false
	}
	block := d.Block()
	tail := block.Instrs[slices.Index(block.Instrs, ssa.Instruction(d))+1:]
	if len(tail) == 1 && len(block.Succs) == 1 {
		if _, ok := tail[0].(*ssa.Jump); ok {
			tail = block.Succs[0].Instrs
		}
	}
	if len(tail) != 2 {
		return false
	}
	_, run := tail[0].(*ssa.RunDefers)
	_, ret := tail[1].(*ssa.Return)
	return run && ret
}

// A deferred function that does nothing except directly call recover
// can turn an escaping panic into an ordinary actor return. A helper
// would instead have to resume its caller with the recovered results.
func (b *body) actorRecovery(d *ssa.Defer) bool {
	if b.end == 0 || b.scope[d] != nil || d.Parent() != b.fn || !emptyRecovery(b.fn) {
		return false
	}
	fn, ok := d.Call.Value.(*ssa.Function)
	if !ok || len(d.Call.Args) != 0 || len(fn.FreeVars) != 0 || len(fn.Blocks) != 1 {
		return false
	}
	called := false
	for _, ins := range fn.Blocks[0].Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.Call:
			f, ok := x.Call.Value.(*ssa.Builtin)
			if called || !ok || f.Object() != types.Universe.Lookup("recover") {
				return false
			}
			called = true
		case *ssa.Return:
			return called && len(x.Results) == 0
		default:
			return false
		}
	}
	return false
}

// Expand direct defers before liveness. A deferred store can park, so
// each exit needs a fresh instruction with the operands evaluated at
// registration. An unlock on either side must keep its place in order.
func (e *emitter) expandDefers(b *body) {
	if !slices.ContainsFunc(b.code, func(ins ssa.Instruction) bool {
		switch ins.(type) {
		case *ssa.Defer, *ssa.RunDefers:
			return true
		}
		return false
	}) {
		return
	}
	exits := deferExits{e: e, b: b, replacements: map[*ssa.Defer]*ssa.Panic{}, budget: 1 << 16}
	stacks := map[*ssa.BasicBlock][]*ssa.Defer{}
	// A back edge must carry exactly the registrations seen on the
	// first trip. Save each header's input until we have the tail.
	headers := map[*ssa.BasicBlock][]*ssa.Defer{}
	for _, edge := range b.loops {
		headers[edge.to] = nil
	}
	var code []ssa.Instruction
	var ordered []*ssa.BasicBlock
	// Splitting an exit appends its other arm to b.blocks.
	for i := 0; i < len(b.blocks); i++ {
		block := b.blocks[i]
		var stack []*ssa.Defer
		first := true
		for _, pred := range block.Preds {
			if _, seen := stacks[pred]; !seen {
				continue
			}
			if first {
				first = false
				stack = slices.Clone(stacks[pred])
			} else if !slices.Equal(stack, stacks[pred]) {
				if !exits.splitReturn(block, stacks) {
					fail(b.fn, block.Instrs[0], "conditional defer at join")
				}
				break
			}
		}
		if _, header := headers[block]; header {
			headers[block] = slices.Clone(stack)
		}
		ordered = append(ordered, block)
		begin := len(code)
		for _, ins := range block.Instrs {
			if len(stack) != 0 && b.guards[ins] {
				branch, failed, next := b.splitFault(block, ins)
				code = append(code, branch)
				block.Instrs = code[begin:len(code):len(code)]
				// Process the fault before the helper's landing block.
				// Recovery adds an incoming result and can leave the
				// caller's registrations pending on that edge.
				begin = len(code)
				code, stacks[failed] = exits.unwind(failed, failed.Instrs[0], code, slices.Clone(stack))
				failed.Instrs = code[begin:len(code):len(code)]
				ordered = append(ordered, failed, next)
				block, begin = next, len(code)
			}
			switch x := ins.(type) {
			case *ssa.Defer:
				if b.unwind[x] == nil && b.mutex[x] == nil && b.atomic[x] == nil && b.wait[x] == nil && b.builtins[x] == nil && !b.actorRecovery(x) {
					if b.end != 0 && (b.scope[x] == nil || b.replacesPayload(x, stack)) {
						exits.replacements[x] = e.replacementPanic(b, x)
					}
					if exits.replacements[x] == nil {
						fail(b.fn, x, "unsupported deferred call")
					}
				}
				stack = append(stack, x)
				continue
			case *ssa.RunDefers, *ssa.Panic:
				code, stack = exits.unwind(block, ins, code, stack)
				continue
			case *ssa.Return:
				if len(stack) != 0 {
					fail(b.fn, x, "unexecuted defer")
				}
				// A panic in RunDefers replaces the actor's return.
				// Unwinding already emitted the final exit, even if
				// an earlier defer recovered that panic.
				if len(code) > begin {
					switch code[len(code)-1].(type) {
					case *ssa.Panic, *ssa.Return:
						continue
					}
				}
			}
			code = append(code, ins)
		}
		block.Instrs = code[begin:len(code):len(code)]
		stacks[block] = stack
	}
	b.blocks = ordered
	for i, block := range ordered {
		block.Index = i
	}
	for _, edge := range b.loops {
		if !slices.Equal(headers[edge.to], stacks[edge.from]) {
			fail(b.fn, edge.tail.Instrs[len(edge.tail.Instrs)-1], "defer stack changes across loop")
		}
	}
	b.code = slices.DeleteFunc(slices.Clone(code), func(ins ssa.Instruction) bool { return b.omit[ins] })
}

type deferExits struct {
	e            *emitter
	b            *body
	replacements map[*ssa.Defer]*ssa.Panic
	budget       int
}

// An ordinary return stops at the caller's defer stack. A panic
// crosses call boundaries until a deferred function recovers it.
// Finish the recovering function's own defers before resuming its
// caller, even if an earlier registration needs to park.
func (u *deferExits) unwind(block *ssa.BasicBlock, ins ssa.Instruction, code []ssa.Instruction, stack []*ssa.Defer) ([]ssa.Instruction, []*ssa.Defer) {
	b := u.b
	_, panicking := ins.(*ssa.Panic)
	run, returning := ins.(*ssa.RunDefers)
	scope := b.scope[ins]
	var recovery *helperRecovery
	recovered := false
	for len(stack) > 0 {
		d := stack[len(stack)-1]
		if (!panicking || recovered) && b.scope[d] != scope {
			break
		}
		stack = stack[:len(stack)-1]
		if u.budget == 0 {
			fail(b.fn, d, "defer expansion exceeds budget")
		}
		u.budget--
		if p := u.replacements[d]; p != nil {
			ins, panicking, recovered = p, true, false
			continue
		}
		if b.actorRecovery(d) {
			recovered, scope = true, nil
			continue
		}
		if result := b.unwind[d]; result != nil {
			// RunDefers already emitted the return adjustments.
			if panicking {
				if r := result.recovery; r != nil {
					recovered, scope, recovery = true, b.scope[d], r
				} else {
					code = u.e.unwindResult(b, result, code, &u.budget)
				}
			}
			continue
		}
		c := *d
		if ch := b.builtins[d]; ch != nil {
			b.builtins[&c] = ch
		} else if op := b.wait[d]; op != nil {
			b.wait[&c] = op
		} else if op := b.mutex[d]; op != nil {
			b.mutex[&c] = op
		} else {
			b.atomic[&c] = b.atomic[d]
		}
		code = append(code, &c)
	}
	switch {
	case !panicking:
		return code, stack
	case recovery != nil:
		// A replacement raised on an ordinary return already has
		// a jump to the landing block. Replace its inputs in place.
		pred := -1
		if returning {
			pred = slices.Index(recovery.landing.Preds, block)
			if pred < 0 || len(block.Succs) != 1 || block.Succs[0] != recovery.landing || recovery.payload == nil {
				fail(b.fn, run, "need a direct return after a replacement panic")
			}
		} else {
			connect(block, recovery.landing)
		}
		if payload := recovery.payload; payload != nil {
			if len(payload.reads) > u.budget {
				fail(b.fn, recovery.closure, "defer expansion exceeds budget")
			}
			u.budget -= len(payload.reads)
			code = payload.edge(code, b.panics[ins], true, pred)
			if returning {
				return code, stack
			}
		} else {
			slot := b.merges[recovery.landing][0]
			slot.inputs = append(slot.inputs, recoveryValue(true))
		}
		ins = &ssa.Jump{}
	case recovered:
		ins = &ssa.Return{}
	}
	return append(code, ins), stack
}

// A terminal actor block can run the incoming stacks separately.
// Only duplicate pauses with no result uses. A phi or a continuation
// after the return would require remapping values and successor edges.
func (u *deferExits) splitReturn(block *ssa.BasicBlock, stacks map[*ssa.BasicBlock][]*ssa.Defer) bool {
	b := u.b
	n := len(block.Instrs)
	if b.end == 0 || len(block.Succs) != 0 || len(b.merges[block]) != 0 || n < 2 {
		return false
	}
	run, ok := block.Instrs[n-2].(*ssa.RunDefers)
	if !ok || run.Parent() != b.fn || b.scope[run] != nil {
		return false
	}
	ret, ok := block.Instrs[n-1].(*ssa.Return)
	if !ok || len(ret.Results) != 0 {
		return false
	}
	for _, ins := range block.Instrs[:n-2] {
		c, ok := ins.(*ssa.Call)
		if !ok || !b.actorMethod(c, "Step") || c.Parent() != b.fn {
			return false
		}
	}

	// Equal stacks must still share a program counter at a pause.
	// Each registration has one stack underneath it because earlier
	// joins with different stacks must already have ended the actor.
	arms := map[*ssa.Defer]*ssa.BasicBlock{}
	preds := block.Preds
	block.Preds = nil
	for _, pred := range preds {
		stack, seen := stacks[pred]
		if !seen {
			return false
		}
		var top *ssa.Defer
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		arm := arms[top]
		if arm == nil {
			arm = block
			if len(arms) != 0 {
				if n > u.budget {
					fail(b.fn, run, "defer expansion exceeds budget")
				}
				u.budget -= n
				arm = &ssa.BasicBlock{Index: len(b.blocks), Instrs: slices.Clone(block.Instrs)}
				for i, ins := range arm.Instrs[:n-2] {
					step := *ins.(*ssa.Call)
					arm.Instrs[i] = &step
				}
				b.blocks = append(b.blocks, arm)
			}
			arms[top] = arm
		} else if !slices.Equal(stack, stacks[arm.Preds[0]]) {
			return false
		}
		pred.Succs[slices.Index(pred.Succs, block)] = arm
		arm.Preds = append(arm.Preds, pred)
	}
	return true
}
