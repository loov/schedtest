package ssac

import (
	"fmt"
	"go/types"
	"slices"
	"strings"
)

// Published references in suspended actors can move during another
// actor's step. The journal only refreshes the current frame. Keep
// movable registers in a separate shared part so that it can undo
// every address change without touching other frames.
func (e *emitter) movable(r origins) bool {
	for _, id := range r.slots {
		if e.collected(id) {
			return true
		}
	}
	return false
}

func (e *emitter) collected(id int) bool {
	return slices.ContainsFunc(e.sites, func(site *backing) bool { return site.id == id })
}

// A slice of length and capacity zero can start one past the backing
// array. Leave a gap so that even this offset identifies the right slot.
func (b backing) stride() int {
	if _, ok := b.elem.(*types.Named); ok { // Only individual nodes have a named type.
		return 1
	}
	return b.size + 1
}

// collect emits a copying collector for typed arrays. Visit shared
// storage first, then suspended actors in ID order. Keep the offset
// within a slot and forward all aliases to the same copy. Process
// arrays of *T before arrays of T so that only reachable slots in the
// former can keep the latter alive.
func (e *emitter) collect() uint64 {
	if e.clock || len(e.sites) > 0 {
		e.line("func @applySSA(s *@worldSSA,c @st.Choice,j *@st.Journal){")
		if e.timerSlots > 0 {
			e.line("defer @expireSSA(s)")
		}
		if e.clock {
			e.line("if c.Actor<0 {s.Clock.Now+=int64(c.Delay);return}")
		}
		e.line("@resumeSSA(s,c,j)")
		if len(e.sites) > 0 {
			e.line("@collectSSA(s)")
		}
		e.line("}")
	}
	if len(e.sites) == 0 {
		return 0
	}
	mask := uint64(1) << len(e.types) // Roots

	e.line("func @collectSSA(s *@worldSSA){")
	order := slices.Clone(e.sites)
	slices.SortStableFunc(order, func(a, b *backing) int {
		return pointerDepth(b.elem) - pointerDepth(a.elem)
	})
	roots := func(matches func(origins) bool) {
		move := func(name string, slice bool) {
			if slice {
				name += ".addr"
			}
			e.line("move(&%s)", name)
		}
		for _, h := range e.headers {
			if matches(h.targets) {
				mask |= uint64(1) << h.id
				move(fmt.Sprintf("s.W%d", h.id), !h.element)
			}
		}
		for _, b := range e.groups {
			l := b.layout
			loop := false
			actors := func() {
				if !loop {
					e.line("for i:=range %s{", e.roots(b))
					loop = true
				}
			}
			for _, v := range b.saved {
				if matches(l.refs[v]) {
					actors()
					_, slice := v.Type().Underlying().(*types.Slice)
					// Inactive root slots are zeroed. Field zero can itself
					// be a moving site if setup has no shared variables.
					guard := e.collected(0) && slices.Contains(l.refs[v].slots, 0)
					if guard {
						var pcs []string
						for _, g := range b.gates {
							if slices.Contains(g.live, v) {
								pcs = append(pcs, fmt.Sprintf("s.%s.PC==%d", b.frame("i"), g.pc))
							}
						}
						e.line("if %s{", strings.Join(pcs, "||"))
					}
					move(e.roots(b)+"[i]."+b.names[v], slice)
					if guard {
						e.line("}")
					}
				}
			}
			if b.stack != nil {
				for _, v := range b.stack.callerRoots {
					if !matches(l.refs[v]) {
						continue
					}
					actors()
					var pcs []string
					for _, c := range b.stack.sites {
						if c.live[v] {
							pcs = append(pcs, fmt.Sprintf("s.%s.Caller.PC==%d", b.frame("i"), c.landing.Index))
						}
					}
					e.line("if %s{", strings.Join(pcs, "||"))
					_, slice := v.Type().Underlying().(*types.Slice)
					move(e.roots(b)+"[i].Caller."+b.names[v], slice)
					e.line("}")
				}
				// Only occupied entries are roots. A cleared address
				// can itself denote the first element of site zero.
				stack := false
				for _, c := range b.stack.edges {
					guard := false
					for k, v := range c.roots {
						if !matches(l.refs[v]) {
							continue
						}
						actors()
						if !stack {
							e.line("for j:=range s.%s.Caller.Depth{", b.frame("i"))
							stack = true
						}
						if len(b.stack.edges) > 1 && !guard {
							e.line("if s.%s.Caller.Returns[j]==%d{", b.frame("i"), c.landing.Index)
							guard = true
						}
						move(fmt.Sprintf("%s[i].Stack[j].R%d", e.roots(b), k), false)
					}
					if guard {
						e.line("}")
					}
				}
				if stack {
					e.line("}")
				}
			}
			if loop {
				e.line("}")
			}
		}
	}
	var nodes []*backing
	for _, slot := range order {
		id := slot.id
		mask |= uint64(3) << id
		if e.nodeIndex(slot.elem) >= 0 {
			nodes = append(nodes, slot)
			continue
		}
		e.line("{ const stride=%d; old:=s.W%d; clear(s.W%d[:]); s.W%d=0", slot.stride(), id, id, id+1)
		e.line("var end [%d]int", len(e.labels))
		e.line(`move:=func(a *@addrSSA){
			if a.base!=%d{return}
			index:=int(a.off)/stride
			if end[index]==0{
				copy(s.W%d[s.W%d:],old[index*stride:(index+1)*stride])
				s.W%d+=stride
				end[index]=s.W%d
			}
			a.off=@wordSSA(end[index]-stride+int(a.off)%%stride)
		}`, id, id, id+1, id+1, id+1)
		// Dead slots in a published pointer array have already been
		// cleared. Setup arrays remain roots for the entire search.
		for i, t := range e.types {
			if pointsInto(t, slot.elem) {
				mask |= uint64(1) << i
				e.line("for i,p:=range s.W%d {if p.base==%d {a:=@unpackSSA(p);move(&a);s.W%d[i]=@packSSA(a)}}", i, id+1, i)
			}
		}
		roots(func(r origins) bool { return slices.Contains(r.slots, id) })
		// A temporary backing such as the arguments to append can
		// have no roots at any scheduling point.
		e.line("_=move}")
	}
	if len(nodes) > 0 {
		e.graphCollector(nodes)
		for i, t := range e.types {
			if e.nodeRoot(i) {
				mask |= uint64(1) << i
				e.line("edge(&s.W%d)", i)
			} else if slices.ContainsFunc(nodes, func(n *backing) bool { return pointsInto(t, n.elem) }) {
				mask |= uint64(1) << i
				e.line("for i:=range s.W%d {edge(&s.W%d[i])}", i, i)
			}
		}
		roots(func(r origins) bool {
			return slices.ContainsFunc(nodes, func(n *backing) bool { return slices.Contains(r.slots, n.id) })
		})
		e.scanNodes(nodes)
	}
	e.line("}")
	return mask
}
