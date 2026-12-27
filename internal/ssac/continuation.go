package ssac

import "golang.org/x/tools/go/ssa"

// The explicit call experiment keeps the same control-flow graph for
// liveness, instruction counts and effects. Each direct call pushes its
// landing block number. All exits deliver a result through one return
// dispatch, even if the helper parked on the way there.
type continuation struct {
	entry, landing *ssa.BasicBlock
	live           map[ssa.Value]bool // needed after the call, excluding its result
}

func (b *body) caller(block *ssa.BasicBlock) *continuation {
	for _, c := range b.calls {
		if c.entry.Index <= block.Index && block.Index < c.landing.Index {
			return c
		}
	}
	return nil
}

// Values needed only by the callee stay in the active frame. Movable
// addresses stay in the journaled roots part, regardless of their owner.
func (g *gate) inCaller(e *emitter, l *layout, v ssa.Value) bool {
	return g.caller != nil && g.caller.live[v] && !e.movable(l.refs[v])
}

func (e *emitter) callerType(b *body) {
	if len(b.calls) == 0 {
		return
	}
	e.line("type caller%sSSA struct{PC int", b.suffix)
	seen := map[ssa.Value]bool{}
	for _, g := range b.gates {
		for _, v := range g.live {
			if g.inCaller(e, b.layout, v) && !seen[v] {
				e.line("%s %s", b.names[v], b.layout.frameType(v))
				seen[v] = true
			}
		}
	}
	e.line("}")
}

func (e *emitter) saveCaller(b *body, g *gate) {
	if g.caller == nil {
		return
	}
	e.line("Caller:caller%sSSA{PC:retPC,", b.suffix)
	for _, v := range g.live {
		if g.inCaller(e, b.layout, v) {
			e.line("%s:%s,", b.names[v], b.layout.encode(v, b.names[v]))
		}
	}
	e.line("},")
}

func (e *emitter) returnDispatch(b *body) {
	if len(b.calls) == 0 {
		return
	}
	e.line("deliver: switch retPC{")
	for _, c := range b.calls {
		slot := b.merges[c.landing][0]
		name := b.names[slot]
		e.line("case %d: %s=returned", c.landing.Index, name)
		if elementPointer(slot.Type()) {
			e.line("a%s=areturned", name)
		}
		e.line("goto B%d", c.landing.Index)
	}
	e.line(`}; panic("invalid return continuation")`)
}
