package compiler

import (
	"fmt"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// The outermost return selects an actor call. Each occupied level
// selects a self call. A single destination needs no saved PC.
type frameStack struct {
	outer       *continuation
	edges       []*continuation
	saved       []ssa.Value
	sites       []*continuation
	capacity    int
	countdown   *returnSlot
	rootCount   int // peak number of movable addresses at a self call
	callerRoots []ssa.Value
}

func (b *body) shareRecursion(l *layout) {
	// Use a deepest expansion as the shared body since a zero-depth
	// call has only the leaf. Sibling calls reuse the same capacity.
	stack := new(frameStack)
	recoverable := true
	for _, c := range b.calls {
		if c.parent != nil {
			continue
		}
		stack.sites = append(stack.sites, c)
		// A choice still needed after the call already has a saved
		// field. Reuse it without keeping a dead choice in the key.
		initial := c.countdown.inputs[0]
		if _, literal := staticIndex(initial); !literal && !c.live[initial] {
			recoverable = false
		}
		if c.limit > stack.capacity {
			stack.capacity, stack.outer = c.limit, c
		}
	}
	landings := make(map[*ssa.Call]*ssa.BasicBlock)
	for _, c := range b.calls {
		if c.parent == stack.outer {
			stack.edges = append(stack.edges, c)
			landings[c.self] = c.landing
		}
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
	for _, edge := range stack.edges {
		b.shareResults(l, edge)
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
		if c.parent != nil && c.parent != stack.outer {
			b.shared[c.landing] = landings[c.self]
		}
	}
}

// A returned pointer can have a different backing at each depth.
// Combine the possibilities at the landing of the same self call.
func (b *body) shareResults(l *layout, edge *continuation) {
	for i, slot := range b.merges[edge.landing] {
		if !elementPointer(slot.Type()) {
			continue
		}
		var bases origins
		for _, c := range b.calls {
			if c.self == edge.self {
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

type stackSlot struct {
	value ssa.Value
	field int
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
	}

	// Only one self call occupies a given level. Each return PC
	// supplies its own register mapping for the same typed fields.
	fields := make(map[types.Type][]int)
	for _, c := range s.edges {
		count := make(map[types.Type]int)
		for _, v := range b.vals {
			if v == s.countdown || s.outer.live[v] || !c.live[v] {
				continue
			}
			if e.movable(b.layout.refs[v]) {
				c.roots = append(c.roots, v)
				continue
			}
			t := v.Type()
			i := count[t]
			if i == len(fields[t]) {
				fields[t] = append(fields[t], len(s.saved))
				s.saved = append(s.saved, v)
			}
			c.stack = append(c.stack, stackSlot{v, fields[t][i]})
			count[t]++
		}
		s.rootCount = max(s.rootCount, len(c.roots))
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
	for _, c := range s.edges {
		var live []string
		for _, slot := range c.stack {
			if slices.Contains(b.layout.refs[slot.value].slots, id) {
				live = append(live, fmt.Sprintf("caller.Stack[i].V%d.base==%d", slot.field, id))
			}
		}
		for k, v := range c.roots {
			if slices.Contains(b.layout.refs[v].slots, id) {
				live = append(live, fmt.Sprintf("%s.Stack[i].R%d.base==%d", e.rootSlot(b), k, id))
			}
		}
		if len(live) == 0 {
			continue
		}
		test := strings.Join(live, "||")
		if len(s.edges) > 1 {
			test = fmt.Sprintf("caller.Returns[i]==%d&&(%s)", c.landing.Index, test)
		}
		tests = append(tests, test)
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

// Use the largest landing index, not the number of callers. A pair
// of return sites can be far apart in the actor's control-flow graph.
func returnPCType(calls []*continuation) string {
	largest := 0
	for _, c := range calls {
		largest = max(largest, c.landing.Index)
	}
	return word(largest)
}

func (s *frameStack) declare(e *emitter, b *body) {
	if s.rootCount > 0 {
		e.line("type @stackRoots%sSSA struct{", b.suffix)
		for i := range s.rootCount {
			e.line("R%d @addrSSA", i)
		}
		e.line("}")
	}
	if len(s.saved) != 0 {
		e.line("type @stack%sSSA struct{", b.suffix)
		for i, v := range s.saved {
			e.line("V%d %s", i, b.layout.frameType(v))
		}
		e.line("}")
	}
	e.line("type @caller%sSSA struct{Depth int", b.suffix)
	if len(s.sites) > 1 {
		e.line("PC %s", returnPCType(s.sites))
	}
	// Store return PCs together. A byte next to a saved int would
	// still cost a word of padding at each occupied level.
	if len(s.edges) > 1 {
		e.line("Returns [%d]%s", s.capacity, returnPCType(s.edges))
	}
	if len(s.saved) != 0 {
		e.line("Stack [%d]@stack%sSSA", s.capacity, b.suffix)
	}
}

func (s *frameStack) push(e *emitter, b *body, c *continuation) {
	if c.parent == nil {
		e.line("caller=@caller%sSSA{", b.suffix)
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
			e.line("%s.Caller=@callerRoots%sSSA{", e.rootSlot(b), b.suffix)
			for _, v := range c.saved {
				if !b.callerSlots[v] {
					b.layout.save(e, v, b.names[v])
				}
			}
			e.line("}")
		}
		return
	}
	if len(s.edges) > 1 {
		e.line("caller.Returns[caller.Depth]=%d", c.landing.Index)
	}
	if len(s.saved) != 0 {
		e.line("caller.Stack[caller.Depth]=@stack%sSSA{", b.suffix)
		for _, slot := range c.stack {
			e.line("V%d:%s,", slot.field, b.layout.encode(slot.value, b.names[slot.value]))
		}
		e.line("}")
	}
	if s.rootCount > 0 {
		e.line("%s.Stack[caller.Depth]=@stackRoots%sSSA{", e.rootSlot(b), b.suffix)
		for i, v := range c.roots {
			e.line("R%d:%s,", i, b.layout.encode(v, b.names[v]))
		}
		e.line("}")
	}
	e.line("caller.Depth++")
}

func (s *frameStack) pop(e *emitter, b *body) {
	e.line("deliver: if caller.Depth>0 {caller.Depth--")
	if len(s.edges) > 1 {
		e.line("pc:=caller.Returns[caller.Depth]")
		e.line("caller.Returns[caller.Depth]=0")
		e.line("switch pc{")
	}
	for _, c := range s.edges {
		if len(s.edges) > 1 {
			e.line("case %d:", c.landing.Index)
		}
		s.restoreCountdown(e, b, c.live)
		for _, slot := range c.stack {
			b.layout.decode(e, slot.value, b.names[slot.value], fmt.Sprintf("caller.Stack[caller.Depth].V%d", slot.field))
		}
		if s.rootCount > 0 {
			top := e.rootSlot(b) + ".Stack[caller.Depth]"
			for i, v := range c.roots {
				b.layout.decode(e, v, b.names[v], fmt.Sprintf("%s.R%d", top, i))
			}
			e.line("%s=@stackRoots%sSSA{}", top, b.suffix)
		}
		// A popped value must not distinguish otherwise identical states.
		if len(s.saved) != 0 {
			e.line("caller.Stack[caller.Depth]=@stack%sSSA{}", b.suffix)
		}
		e.land(b, c)
	}
	if len(s.edges) > 1 {
		e.line(`}; panic("invalid recursive continuation")`)
	}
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
