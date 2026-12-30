package compiler

import (
	"fmt"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

// publish follows the backing of a value written into a shared cell.
// Appending can keep the destination or allocate a fresh backing.
// Scalar elements copied from the source do not carry aliases.
func (e *emitter) publish(b *body, v ssa.Value) {
	for {
		// Inlined calls and tuple extracts name their result in the
		// expanded body. Only that result can escape through the store.
		if source := b.results[v]; source != nil {
			v = source
			continue
		}
		var elem types.Type
		var inputs []ssa.Value
		switch x := v.(type) {
		case *ssa.Phi:
			inputs = x.Edges
		case *returnSlot:
			inputs = x.inputs
		case *ssa.Slice:
			v = x.X
			continue
		case *ssa.IndexAddr:
			v = x.X
			continue
		case *ssa.Alloc:
			// A setup closure can retain the original allocation as
			// its binding. The world already owns the scalar field.
			if _, ok := e.scalarCapture(b, x); ok {
				return
			}
			elem = x.Type().(*types.Pointer).Elem()
			if a, ok := elem.(*types.Array); ok {
				elem = a.Elem()
			}
		case *ssa.MakeSlice:
			elem = x.Type().Underlying().(*types.Slice).Elem()
		case *ssa.Call:
			if builtin(x) == "append" {
				elem = x.Type().Underlying().(*types.Slice).Elem()
			}
		}
		if inputs != nil {
			// A chain of diamonds can have exponentially many paths
			// to one backing. Follow each join only once.
			if !e.publishedJoins[v] {
				e.publishedJoins[v] = true
				for _, input := range inputs {
					e.publish(b, input)
				}
			}
			return
		}
		// Stop at setup storage or a load from another cell. planViews
		// rejects sources without a known backing.
		if elem == nil || e.published[v] != nil {
			return
		}
		e.published[v] = &backing{id: len(e.types), elem: elem}
		e.sites = append(e.sites, e.published[v])
		// Each site has a flat array and a cursor. Allocate in execution
		// order so that equal publications by different actors can merge.
		e.types = append(e.types, types.NewArray(elem, 0), types.Typ[types.Int])
		if call, ok := v.(*ssa.Call); ok {
			v = call.Call.Args[0]
			continue
		}
		return
	}
}

// An actor can allocate at a given site at most once. Advancing a
// cursor by a full slot (including unused capacity) keeps different
// allocations disjoint. The journal rolls the cursor back with the data.
func (l *layout) fresh(e *emitter, g *gate, v ssa.Value, name string) string {
	slot := l.alloc[v]
	if slot.id >= l.shared {
		e.line("a%s=@addrSSA{base:%d}", name, slot.id)
		return slot.name()
	}
	cursor := slot.id + 1
	g.read |= 1 << cursor
	g.write |= 1 << cursor
	e.line("a%s=@addrSSA{base:%d,off:@wordSSA(s.W%d)}", name, slot.id, cursor)
	e.line("s.W%d+=%d", cursor, slot.stride())
	if e.nodeIndex(slot.elem) >= 0 {
		return fmt.Sprintf("s.W%d[a%s.off:s.W%d]", slot.id, name, cursor)
	}
	return fmt.Sprintf("s.W%d[a%s.off:s.W%d-1:s.W%d-1]", slot.id, name, cursor, cursor)
}
