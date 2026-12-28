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
	replacements := map[*ssa.Defer]*ssa.Panic{}
	stacks := map[*ssa.BasicBlock][]*ssa.Defer{}
	// A back edge must carry exactly the registrations seen on the
	// first trip. Save each header's input until we have the tail.
	headers := map[*ssa.BasicBlock][]*ssa.Defer{}
	for _, edge := range b.loops {
		headers[edge.to] = nil
	}
	var code []ssa.Instruction
	var ordered []*ssa.BasicBlock
	budget := 1 << 16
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
				if !b.splitUnlockExit(block, stack, stacks[pred]) {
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
				branch, next := b.splitFault(block, ins)
				code = append(code, branch)
				block.Instrs = code[begin:len(code):len(code)]
				stacks[block] = slices.Clone(stack)
				ordered = append(ordered, next)
				block, begin = next, len(code)
			}
			switch x := ins.(type) {
			case *ssa.Defer:
				if b.unwind[x] == nil && b.mutex[x] == nil && b.atomic[x] == nil && b.wait[x] == nil && b.builtins[x] == nil && !b.actorRecovery(x) {
					if b.end != 0 && b.scope[x] == nil {
						replacements[x] = e.replacementPanic(b, x)
					}
					if replacements[x] == nil {
						fail(b.fn, x, "unsupported deferred call")
					}
				}
				stack = append(stack, x)
				continue
			case *ssa.RunDefers, *ssa.Panic:
				// A helper return pops just its own registrations.
				// A panic unwinds all pending calls.
				_, panicking := ins.(*ssa.Panic)
				recovered := false
				for len(stack) > 0 {
					d := stack[len(stack)-1]
					if !panicking && b.scope[d] != b.scope[ins] {
						break
					}
					stack = stack[:len(stack)-1]
					if budget == 0 {
						fail(b.fn, d, "defer expansion exceeds budget")
					}
					budget--
					if p := replacements[d]; p != nil {
						ins, panicking, recovered = p, true, false
						continue
					}
					if b.actorRecovery(d) {
						recovered = true
						continue
					}
					if result := b.unwind[d]; result != nil {
						// RunDefers already emitted the return adjustments.
						// A panic must still run their scheduling operations.
						if panicking {
							code = e.unwindResult(b, result, code, &budget)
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
				if !panicking {
					continue
				}
				if recovered {
					ins = &ssa.Return{}
				}
			case *ssa.Return:
				if len(stack) != 0 {
					fail(b.fn, x, "unexecuted defer")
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

// An actor that defers an unlock only on a successful try can have
// a common implicit return. Give each arm its own exit so checkLocks
// sees the ownership on that arm. Keep joins with work left to do
// subject to the ordinary equal-stack rule.
func (b *body) splitUnlockExit(block *ssa.BasicBlock, left, right []*ssa.Defer) bool {
	if len(block.Preds) != 2 || len(block.Succs) != 0 || len(b.merges[block]) != 0 || len(block.Instrs) != 2 {
		return false
	}
	_, run := block.Instrs[0].(*ssa.RunDefers)
	ret, ok := block.Instrs[1].(*ssa.Return)
	if !run || !ok || len(ret.Results) != 0 || len(left)+len(right) != 1 {
		return false
	}
	if len(left) == 0 {
		left = right
	}
	if op := b.mutex[left[0]]; op == nil || !op.release {
		return false
	}
	pred := block.Preds[1]
	other := &ssa.BasicBlock{Index: len(b.blocks), Instrs: block.Instrs, Preds: []*ssa.BasicBlock{pred}}
	pred.Succs[slices.Index(pred.Succs, block)] = other
	block.Preds = block.Preds[:1]
	b.blocks = append(b.blocks, other)
	return true
}
