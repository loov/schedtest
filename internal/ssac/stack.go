package ssac

import (
	"fmt"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// The self call always returns to the same block. Only the outermost
// return depends on which actor call started the recursion.
type frameStack struct {
	outer, inner *continuation
	sites        []*continuation
	capacity     int
	countdown    *returnSlot
	roots        []ssa.Value // movable addresses, separate from the private stack
	callerRoots  []ssa.Value
}

func (b *body) shareRecursion(l *layout) {
	// Each chain ends with the actor call. Use the longest chain for
	// the emitted body since a zero-depth call has only the leaf.
	stack := new(frameStack)
	start := 0
	recoverable := true
	for i, c := range b.calls {
		if c.parent != nil {
			if i+1 == len(b.calls) || c.parent != b.calls[i+1] {
				return
			}
			continue
		}
		stack.sites = append(stack.sites, c)
		// A choice still needed after the call already has a saved
		// field. Reuse it without keeping a dead choice in the key.
		initial := c.countdown.inputs[0]
		if _, literal := staticIndex(initial); !literal && !c.live[initial] {
			recoverable = false
		}
		if depth := i - start; depth > stack.capacity {
			stack.capacity = depth
			stack.outer, stack.inner = c, b.calls[i-1]
		}
		start = i + 1
	}
	if recoverable {
		stack.countdown = stack.outer.countdown
	}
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
			for _, c := range b.calls {
				if c.parent != nil {
					bases.include(l.refs[b.merges[c.landing][i]])
				}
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
	for _, c := range b.calls {
		if c == stack.outer {
			continue
		}
		for original, block := range c.blocks {
			b.shared[block] = stack.outer.blocks[original]
		}
		// Expanding a self call splits the original block. The
		// suffix starts at the landing, including on the way back
		// from the specialized base case.
		if c.parent != nil && c != stack.inner {
			b.shared[c.landing] = stack.inner.landing
		}
	}
}

func (s *frameStack) plan(e *emitter, b *body) {
	for _, v := range b.vals {
		// With one actor call all its views are live at each helper
		// gate. With several, save only the selected caller's values.
		_, ref := b.layout.refs[v]
		saved := false
		for _, c := range s.sites {
			if !c.live[v] || ref && len(s.sites) == 1 {
				continue
			}
			c.saved = append(c.saved, v)
			saved = true
		}
		if saved {
			if e.movable(b.layout.refs[v]) {
				s.callerRoots = append(s.callerRoots, v)
			} else {
				b.callerSlots[v] = true
			}
		}
		if v != s.countdown && !s.outer.live[v] && s.inner.live[v] {
			if e.movable(b.layout.refs[v]) {
				s.roots = append(s.roots, v)
			} else {
				s.inner.saved = append(s.inner.saved, v)
			}
		}
	}
}

// Each suspended level decremented the argument once. The initial
// value belongs to the active call site, even when it came from Choose.
func (s *frameStack) restoreCountdown(e *emitter, b *body, live map[ssa.Value]bool) {
	if s.countdown == nil || !live[s.countdown] {
		return
	}
	if len(s.sites) > 1 {
		e.line("switch caller.PC{")
	}
	for _, c := range s.sites {
		if len(s.sites) > 1 {
			e.line("case %d:", c.landing.Index)
		}
		initial := c.countdown.inputs[0]
		if n, ok := staticIndex(initial); ok {
			e.line("%s=%d-caller.Depth", b.names[s.countdown], n)
		} else {
			e.line("%s=caller.%s-caller.Depth", b.names[s.countdown], b.names[initial])
		}
	}
	if len(s.sites) > 1 {
		e.line("}")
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
	var held []string
	if len(tests) > 0 {
		held = append(held, "func()bool{for i:=range caller.Depth{if "+strings.Join(tests, "||")+"{return true}};return false}()")
	}
	if len(s.sites) > 1 {
		for _, c := range s.sites {
			active := fmt.Sprintf("caller.PC==%d", c.landing.Index)
			for v, slot := range b.layout.alloc {
				if slot.id == id && c.live[v] {
					if _, direct := v.(*ssa.Alloc); direct {
						held = append(held, active)
					}
				}
			}
			for _, v := range c.saved {
				if slices.Contains(b.layout.refs[v].slots, id) {
					field := s.savedField(e, b, v)
					if _, slice := v.Type().Underlying().(*types.Slice); slice {
						field += ".addr"
					}
					held = append(held, fmt.Sprintf("%s&&%s.base==%d", active, field, id))
				}
			}
		}
	}
	return strings.Join(held, "||")
}

func (s *frameStack) declare(e *emitter, b *body) {
	if len(s.roots) > 0 {
		e.line("type stackRoots%sSSA struct{", b.suffix)
		for i := range s.roots {
			e.line("R%d addrSSA", i)
		}
		e.line("}")
	}
	if len(s.inner.saved) > 0 {
		e.line("type stack%sSSA struct{", b.suffix)
		for _, v := range s.inner.saved {
			e.line("%s %s", b.names[v], b.layout.frameType(v))
		}
		e.line("}")
	}
	e.line("type caller%sSSA struct{Depth int", b.suffix)
	if len(s.sites) > 1 {
		e.line("PC int")
	}
	if len(s.inner.saved) > 0 {
		e.line("Stack [%d]stack%sSSA", s.capacity, b.suffix)
	}
}

func (s *frameStack) push(e *emitter, b *body, c *continuation) {
	if c.parent == nil {
		e.line("caller=caller%sSSA{", b.suffix)
		if len(s.sites) > 1 {
			e.line("PC:%d,", c.landing.Index)
		}
		for _, v := range c.saved {
			if b.callerSlots[v] {
				b.layout.save(e, v, b.names[v])
			}
		}
		e.line("}")
		if len(s.callerRoots) > 0 {
			e.line("%s.Caller=callerRoots%sSSA{", e.rootSlot(b), b.suffix)
			for _, v := range c.saved {
				if !b.callerSlots[v] {
					b.layout.save(e, v, b.names[v])
				}
			}
			e.line("}")
		}
		return
	}
	if len(c.saved) > 0 {
		e.line("caller.Stack[caller.Depth]=stack%sSSA{", b.suffix)
		for _, v := range c.saved {
			b.layout.save(e, v, b.names[v])
		}
		e.line("}")
	}
	if len(s.roots) > 0 {
		e.line("%s.Stack[caller.Depth]=stackRoots%sSSA{", e.rootSlot(b), b.suffix)
		for i, v := range s.roots {
			e.line("R%d:%s,", i, b.layout.encode(v, b.names[v]))
		}
		e.line("}")
	}
	e.line("caller.Depth++")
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
	if len(s.sites) > 1 {
		e.line("switch caller.PC{")
	}
	for _, c := range s.sites {
		if len(s.sites) > 1 {
			e.line("case %d:", c.landing.Index)
		}
		for _, v := range c.saved {
			b.layout.decode(e, v, b.names[v], s.savedField(e, b, v))
		}
		e.land(b, c)
	}
	if len(s.sites) > 1 {
		e.line(`}; panic("invalid return continuation")`)
	}
}

func (s *frameStack) savedField(e *emitter, b *body, v ssa.Value) string {
	if b.callerSlots[v] {
		return "caller." + b.names[v]
	}
	return e.rootSlot(b) + ".Caller." + b.names[v]
}
