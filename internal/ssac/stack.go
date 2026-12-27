package ssac

import "golang.org/x/tools/go/ssa"

// One call from the actor and one self call give every recursive
// frame the same return address. Only the depth and the values live
// after the self call vary. The countdown proof bounds the array.
type frameStack struct {
	outer, inner *continuation
}

func (b *body) shareRecursion() {
	for i, c := range b.calls[:len(b.calls)-1] {
		if c.parent != b.calls[i+1] {
			return
		}
	}
	stack := &frameStack{outer: b.calls[len(b.calls)-1], inner: b.calls[len(b.calls)-2]}
	b.stack = stack
	b.shared = make(map[*ssa.BasicBlock]*ssa.BasicBlock)
	for _, c := range b.calls[:len(b.calls)-1] {
		for original, block := range c.blocks {
			b.shared[block] = stack.outer.blocks[original]
		}
		// Expanding a self call splits the original block. The
		// suffix starts at the landing, including on the way back
		// from the specialized base case.
		if c != stack.inner {
			b.shared[c.landing] = stack.inner.landing
		}
	}
}

func (s *frameStack) plan(b *body) {
	for _, v := range b.vals {
		switch {
		case s.outer.live[v]:
			s.outer.saved = append(s.outer.saved, v)
			b.callerSlots[v] = true
		case s.inner.live[v]:
			s.inner.saved = append(s.inner.saved, v)
		}
	}
}

func (s *frameStack) declare(e *emitter, b *body) {
	e.line("type stack%sSSA struct{", b.suffix)
	for _, v := range s.inner.saved {
		e.line("%s %s", b.names[v], b.layout.frameType(v))
	}
	e.line("}")
	e.line("type caller%sSSA struct{Depth int; Stack [%d]stack%sSSA", b.suffix, len(b.calls)-1, b.suffix)
}

func (s *frameStack) push(e *emitter, b *body, c *continuation) {
	if c == s.outer {
		e.line("caller=caller%sSSA{", b.suffix)
	} else {
		e.line("caller.Stack[caller.Depth]=stack%sSSA{", b.suffix)
	}
	for _, v := range c.saved {
		e.line("%s:%s,", b.names[v], b.names[v])
	}
	e.line("}")
	if c == s.inner {
		e.line("caller.Depth++")
	}
}

func (s *frameStack) pop(e *emitter, b *body) {
	e.line("deliver: if caller.Depth>0 {caller.Depth--")
	for _, v := range s.inner.saved {
		e.line("%s=caller.Stack[caller.Depth].%s", b.names[v], b.names[v])
	}
	// A popped value must not distinguish otherwise identical states.
	e.line("caller.Stack[caller.Depth]=stack%sSSA{}", b.suffix)
	e.land(b, s.inner)
	e.line("}")
	for _, v := range s.outer.saved {
		e.line("%s=caller.%s", b.names[v], b.names[v])
	}
	e.land(b, s.outer)
}
