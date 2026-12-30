package compiler

import (
	"fmt"

	"golang.org/x/tools/go/ssa"
)

// The explicit call experiment keeps the same control-flow graph for
// liveness, instruction counts and effects. Each direct call pushes its
// landing block number. All exits deliver results through one return
// dispatch, even if the helper parked on the way there.
type continuation struct {
	entry, landing *ssa.BasicBlock
	parent         *continuation
	self           *ssa.Call // original instruction for a recursive edge
	limit          int
	countdown      *returnSlot
	blocks         map[*ssa.BasicBlock]*ssa.BasicBlock
	saved          []ssa.Value
	stack          []stackSlot
	roots          []ssa.Value
	live           map[ssa.Value]bool // needed after the call, excluding its results
}

// Expansion finishes each nested call before its parent. The first
// enclosing interval therefore owns the innermost active frame.
func (b *body) caller(block *ssa.BasicBlock) *continuation {
	for _, c := range b.calls {
		if c.entry.Index <= block.Index && block.Index < c.landing.Index {
			return c
		}
	}
	return nil
}

// Each register saved by a call can use the same field before the
// call and after return. While the helper runs, its caller occupies
// those fields. Movable references always stay in the journaled roots.
func (b *body) planCallerSlots(e *emitter) {
	if len(b.calls) == 0 {
		return
	}
	b.callerSlots = make(map[ssa.Value]bool)
	if b.stack != nil {
		b.stack.plan(e, b)
		return
	}
	if b.shared != nil {
		for _, c := range b.calls {
			for _, v := range b.vals {
				if c.live[v] {
					c.saved = append(c.saved, v)
					b.callerSlots[v] = true
				}
			}
		}
		return
	}
	for _, g := range b.gates {
		if g.caller == nil {
			continue
		}
		for _, v := range g.live {
			if g.caller.live[v] && !e.movable(b.layout.refs[v]) {
				b.callerSlots[v] = true
			}
		}
	}
}

func (e *emitter) callerType(b *body) {
	if len(b.calls) == 0 {
		return
	}
	if b.stack != nil {
		b.stack.declare(e, b)
	} else {
		e.line("type @caller%sSSA struct{PC int", b.suffix)
	}
	for _, v := range b.vals {
		if b.callerSlots[v] {
			e.line("%s %s", b.names[v], b.layout.frameType(v))
		}
	}
	e.line("}")
}

func (e *emitter) saveCaller(b *body, g *gate) {
	switch {
	case g.caller != nil && b.shared != nil:
		e.line("Caller:caller,")
		return
	case g.caller != nil:
		e.line("Caller:@caller%sSSA{PC:caller.PC,", b.suffix)
	case len(b.callerSlots) > 0:
		e.line("Caller:@caller%sSSA{", b.suffix)
	default:
		return
	}
	for i, v := range g.live {
		if g.slots[i] == nil {
			e.line("%s:%s,", b.names[v], b.layout.encode(v, b.names[v]))
		}
	}
	e.line("},")
}

// All calls target the same function. Their landing slots describe the
// shared return registers after record results have been split into fields.
func (e *emitter) returnLocals(b *body) {
	if len(b.calls) == 0 {
		return
	}
	e.line("var caller @caller%sSSA", b.suffix)
	for i, slot := range b.merges[b.calls[0].landing] {
		e.line("var returned%d %s", i, e.nativeType(slot.Type()))
		if elementPointer(slot.Type()) {
			e.line("var areturned%d @addrSSA; _=areturned%d", i, i)
		}
	}
}

func (e *emitter) deliver(b *body, c *continuation, pred int, arg func(ssa.Value) string) {
	for i, slot := range b.merges[c.landing] {
		// A shared body can return to a site that uses a pointer
		// even if this particular expansion discards it.
		_, ref := b.layout.refs[slot]
		if b.stack != nil && elementPointer(slot.Type()) {
			ref = true
		}
		dst, src := b.layout.moveTo(fmt.Sprintf("returned%d", i), ref, slot.inputs[pred], arg)
		e.line("%s=%s", dst, src)
	}
	e.line("goto deliver")
}

func (e *emitter) returnDispatch(b *body) {
	if len(b.calls) == 0 {
		return
	}
	if b.stack != nil {
		b.stack.pop(e, b)
		return
	}
	e.line("deliver: switch caller.PC{")
	for _, c := range b.calls {
		e.line("case %d:", c.landing.Index)
		for _, v := range c.saved {
			e.line("%s=caller.%s", b.names[v], b.names[v])
		}
		// Each recursive expansion has a fixed parent. Restore its
		// return PC even when it returns without another suspension.
		if c.parent != nil {
			e.line("caller.PC=%d", c.parent.landing.Index)
		}
		e.land(b, c)
	}
	e.line(`}; panic("invalid return continuation")`)
}

func (e *emitter) land(b *body, c *continuation) {
	for i, slot := range b.merges[c.landing] {
		name := b.names[slot]
		e.line("%s=returned%d", name, i)
		// A discarded tuple has no Extract to track its address.
		if _, ok := b.layout.refs[slot]; ok {
			e.line("a%s=areturned%d", name, i)
		}
	}
	e.line("goto B%d", c.landing.Index)
}
