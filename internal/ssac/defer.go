package ssac

import (
	"slices"

	"golang.org/x/tools/go/ssa"
)

// Expand direct defers before liveness. A deferred store can park, so
// each exit needs a fresh instruction with the operands evaluated at
// registration. An unlock on either side must keep its place in order.
func (b *body) expandDefers() {
	if !slices.ContainsFunc(b.code, func(ins ssa.Instruction) bool {
		switch ins.(type) {
		case *ssa.Defer, *ssa.RunDefers:
			return true
		}
		return false
	}) {
		return
	}
	stacks := map[*ssa.BasicBlock][]*ssa.Defer{}
	// A back edge must carry exactly the registrations seen on the
	// first trip. Save each header's input until we have the tail.
	headers := map[*ssa.BasicBlock][]*ssa.Defer{}
	for _, edge := range b.loops {
		headers[edge.to] = nil
	}
	var code []ssa.Instruction
	budget := 1 << 16
	for _, block := range b.blocks {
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
				fail(b.fn, block.Instrs[0], "conditional defer at join")
			}
		}
		if _, header := headers[block]; header {
			headers[block] = slices.Clone(stack)
		}
		begin := len(code)
		for _, ins := range block.Instrs {
			switch x := ins.(type) {
			case *ssa.Defer:
				if b.mutex[x] == nil && b.atomic[x] == nil && b.wait[x] == nil {
					fail(b.fn, x, "need a deferred unlock, Done or atomic store")
				}
				stack = append(stack, x)
				continue
			case *ssa.RunDefers, *ssa.Panic:
				// A helper return pops just its own registrations.
				// A panic unwinds all pending calls.
				_, panicking := ins.(*ssa.Panic)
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
					c := *d
					if op := b.wait[d]; op != nil {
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
	for _, edge := range b.loops {
		if !slices.Equal(headers[edge.to], stacks[edge.from]) {
			fail(b.fn, edge.tail.Instrs[len(edge.tail.Instrs)-1], "defer stack changes across loop")
		}
	}
	b.code = slices.DeleteFunc(slices.Clone(code), func(ins ssa.Instruction) bool { return b.omit[ins] })
}
