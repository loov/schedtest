package ssac

import (
	"fmt"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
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
func (e *emitter) collect(l *layout, saved []ssa.Value, names map[ssa.Value]string, gates []gate) uint64 {
	if len(e.sites) == 0 {
		return 0
	}
	mask := uint64(1) << len(e.types) // Roots
	e.line("type rootsSSA struct {")
	for _, v := range saved {
		if e.movable(l.refs[v]) {
			e.line("%s %s", names[v], l.frameType(v))
		}
	}
	e.line("}")
	e.line("func applySSA(s *worldSSA,c st.Choice,j *st.Journal){resumeSSA(s,c,j);collectSSA(s)}")
	e.line("func collectSSA(s *worldSSA){")
	order := slices.Clone(e.sites)
	slices.SortStableFunc(order, func(a, b *backing) int {
		return pointerDepth(b.elem) - pointerDepth(a.elem)
	})
	roots := func(matches func(origins) bool) {
		move := func(name string, slice bool) {
			if slice {
				name += ".addrSSA"
			}
			e.line("move(&%s)", name)
		}
		for _, h := range e.headers {
			if matches(h.targets) {
				mask |= uint64(1) << h.id
				move(fmt.Sprintf("s.W%d", h.id), !h.element)
			}
		}
		loop := false
		for _, v := range saved {
			if matches(l.refs[v]) {
				if !loop {
					e.line("for i:=range s.Roots{")
					loop = true
				}
				_, slice := v.Type().Underlying().(*types.Slice)
				// Inactive root slots are zeroed. Field zero can itself
				// be a moving site if setup has no shared variables.
				guard := e.collected(0) && slices.Contains(l.refs[v].slots, 0)
				if guard {
					var pcs []string
					for _, g := range gates {
						if slices.Contains(g.live, v) {
							pcs = append(pcs, fmt.Sprintf("s.Actors[i].PC==%d", g.pc))
						}
					}
					e.line("if %s{", strings.Join(pcs, "||"))
				}
				move("s.Roots[i]."+names[v], slice)
				if guard {
					e.line("}")
				}
			}
		}
		if loop {
			e.line("}")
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
		e.line(`move:=func(a *addrSSA){
			if a.base!=%d{return}
			index:=int(a.off)/stride
			if end[index]==0{
				copy(s.W%d[s.W%d:],old[index*stride:(index+1)*stride])
				s.W%d+=stride
				end[index]=s.W%d
			}
			a.off=wordSSA(end[index]-stride+int(a.off)%%stride)
		}`, id, id, id+1, id+1, id+1)
		// Dead slots in a published pointer array have already been
		// cleared. Setup arrays remain roots for the entire search.
		for i, t := range e.types {
			if pointsInto(t, slot.elem) {
				mask |= uint64(1) << i
				e.line("for i,p:=range s.W%d {if p.base==%d {a:=unpackSSA(p);move(&a);s.W%d[i]=packSSA(a)}}", i, id+1, i)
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
