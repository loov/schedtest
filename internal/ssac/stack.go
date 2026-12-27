package ssac

import (
	"fmt"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// One call from the actor and one self call give every recursive
// frame the same return address. Only the depth and the values live
// after the self call vary. The countdown proof bounds the array.
type frameStack struct {
	outer, inner *continuation
	roots        []ssa.Value // movable addresses, separate from the private stack
}

func (b *body) shareRecursion(l *layout) {
	for i, c := range b.calls[:len(b.calls)-1] {
		if c.parent != b.calls[i+1] {
			return
		}
	}
	stack := &frameStack{outer: b.calls[len(b.calls)-1], inner: b.calls[len(b.calls)-2]}
	// A shared parameter can refer to a different array at each
	// depth. Decode and charge accesses against every possible base.
	for i, slot := range b.merges[stack.outer.entry] {
		if elementPointer(slot.Type()) {
			var bases origins
			for _, c := range b.calls {
				bases.include(l.refs[b.merges[c.entry][i]])
			}
			l.refs[slot] = bases
		}
	}
	// All recursive returns land in the same register. A callee may
	// return a different parameter at each depth, even when its caller
	// consumes that pointer and returns an unrelated address.
	for i, slot := range b.merges[stack.inner.landing] {
		if elementPointer(slot.Type()) {
			var bases origins
			for _, c := range b.calls[:len(b.calls)-1] {
				bases.include(l.refs[b.merges[c.landing][i]])
			}
			l.refs[slot] = bases
			for v, result := range b.results {
				if result == slot {
					l.refs[v] = bases
				}
			}
		}
	}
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

func (s *frameStack) plan(e *emitter, b *body) {
	for _, v := range b.vals {
		switch {
		case v == s.outer.countdown:
			continue
		case s.outer.live[v]:
			if _, ref := b.layout.refs[v]; ref {
				continue
			}
			s.outer.saved = append(s.outer.saved, v)
			b.callerSlots[v] = true
		case s.inner.live[v]:
			if e.movable(b.layout.refs[v]) {
				s.roots = append(s.roots, v)
			} else {
				s.inner.saved = append(s.inner.saved, v)
			}
		}
	}
}

// With one self call per level and a literal starting depth, the
// countdown parameter is the unused capacity of the stack. A Choose
// supplies only an upper bound and needs its actual value saved.
func (s *frameStack) restoreCountdown(e *emitter, b *body, live map[ssa.Value]bool) {
	if v := s.outer.countdown; v != nil && live[v] {
		e.line("%s=%d-caller.Depth", b.names[v], len(b.calls)-1)
	}
}

// A suspended caller can be the last owner of a private array. A
// parameter may switch between private and published storage as the
// recursion descends, so check the saved base at each occupied depth.
func (s *frameStack) holds(e *emitter, b *body, id int) string {
	var tests []string
	for _, v := range s.inner.saved {
		if slices.Contains(b.layout.refs[v].slots, id) {
			tests = append(tests, fmt.Sprintf("caller.Stack[i].%s.base==%d", b.names[v], id))
		}
	}
	for k, v := range s.roots {
		if slices.Contains(b.layout.refs[v].slots, id) {
			tests = append(tests, fmt.Sprintf("%s.Stack[i].R%d.base==%d", e.rootSlot(b), k, id))
		}
	}
	if len(tests) == 0 {
		return ""
	}
	return "func()bool{for i:=range caller.Depth{if " + strings.Join(tests, "||") + "{return true}};return false}()"
}

func (s *frameStack) declare(e *emitter, b *body) {
	if len(s.roots) > 0 {
		e.line("type stackRoots%sSSA struct{", b.suffix)
		for i := range s.roots {
			e.line("R%d addrSSA", i)
		}
		e.line("}")
	}
	if len(s.inner.saved) == 0 {
		e.line("type caller%sSSA struct{Depth int", b.suffix)
		return
	}
	e.line("type stack%sSSA struct{", b.suffix)
	for _, v := range s.inner.saved {
		e.line("%s %s", b.names[v], b.layout.frameType(v))
	}
	e.line("}")
	e.line("type caller%sSSA struct{Depth int; Stack [%d]stack%sSSA", b.suffix, len(b.calls)-1, b.suffix)
}

func (s *frameStack) push(e *emitter, b *body, c *continuation) {
	if c == s.outer || len(c.saved) > 0 {
		if c == s.outer {
			e.line("caller=caller%sSSA{", b.suffix)
		} else {
			e.line("caller.Stack[caller.Depth]=stack%sSSA{", b.suffix)
		}
		for _, v := range c.saved {
			b.layout.save(e, v, b.names[v])
		}
		e.line("}")
	}
	if c == s.inner {
		if len(s.roots) > 0 {
			e.line("%s.Stack[caller.Depth]=stackRoots%sSSA{", e.rootSlot(b), b.suffix)
			for i, v := range s.roots {
				e.line("R%d:%s,", i, b.layout.encode(v, b.names[v]))
			}
			e.line("}")
		}
		e.line("caller.Depth++")
	}
}

func (s *frameStack) pop(e *emitter, b *body) {
	e.line("deliver: if caller.Depth>0 {caller.Depth--")
	s.restoreCountdown(e, b, s.inner.live)
	for _, v := range s.inner.saved {
		b.layout.decode(e, v, b.names[v], "caller.Stack[caller.Depth]."+b.names[v])
	}
	if len(s.roots) > 0 {
		top := e.rootSlot(b) + ".Stack[caller.Depth]"
		for i, v := range s.roots {
			b.layout.decode(e, v, b.names[v], fmt.Sprintf("%s.R%d", top, i))
		}
		e.line("%s=stackRoots%sSSA{}", top, b.suffix)
	}
	// A popped value must not distinguish otherwise identical states.
	if len(s.inner.saved) > 0 {
		e.line("caller.Stack[caller.Depth]=stack%sSSA{}", b.suffix)
	}
	e.land(b, s.inner)
	e.line("}")
	for _, v := range s.outer.saved {
		e.line("%s=caller.%s", b.names[v], b.names[v])
	}
	e.land(b, s.outer)
}
