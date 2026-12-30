package compiler

import (
	"fmt"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

type initialEdge struct{ dst, src setupView }

// Depth orders the outer arrays before their referents.
func pointerDepth(t types.Type) int {
	n := 0
	for {
		p, ok := t.(*types.Pointer)
		if !ok {
			return n
		}
		n++
		t = p.Elem()
	}
}

func (e *emitter) element(t types.Type) bool {
	_, indirect := t.(*types.Pointer)
	for {
		p, ok := t.(*types.Pointer)
		if !ok {
			return scalar(t) || indirect && e.node(t)
		}
		t = p.Elem()
	}
}

// A native pointer lives only in a register. In memory, a pointer is
// an address into the current snapshot, including in slices used by
// copy and append. Taking the address of such a cell yields *addrSSA.
func (e *emitter) storedType(t types.Type) string {
	if registerScalar(t) {
		return t.Underlying().String()
	}
	if _, ok := t.(*types.Pointer); ok {
		return pattern("@addrSSA")
	}
	if id := e.nodeIndex(t); id >= 0 {
		return Fragment("@node%dSSA", id)
	}
	return t.String()
}

func (e *emitter) nativeType(t types.Type) string {
	if isTime(t) {
		return pattern("@st.ModelTime")
	}
	if scalar(t.Underlying()) {
		return t.Underlying().String()
	}
	switch t := t.(type) {
	case *types.Pointer:
		if a, ok := t.Elem().(*types.Array); ok {
			return fmt.Sprintf("*[%d]%s", a.Len(), e.storedType(a.Elem()))
		}
		return "*" + e.storedType(t.Elem())
	case *types.Slice:
		return "[]" + e.storedType(t.Elem())
	}
	return t.String()
}

// A zero-initialized array must contain nil pointers even if field
// zero is a valid target. Store one-based field numbers in elements.
// Registers use the usual field number or a reserved ID for nil.
func (e *emitter) edgeCode(nilID int) {
	e.line("const @nilSSA @wordSSA=%d", nilID)
	e.line(`func @packSSA(a @addrSSA)@addrSSA{
  if a.base==@nilSSA{return @addrSSA{}}
  a.base++
  return a
 }
 func @unpackSSA(a @addrSSA)@addrSSA{
  if a.base==0{return @addrSSA{base:@nilSSA}}
  a.base--
  return a
 }`)
}

// A pointer read from an arbitrary element can address any compatible
// shared backing. Private slots cannot be stored in a pointer element.
func (e *emitter) targets(elem types.Type) origins {
	var r origins
	for id, t := range e.types {
		a, ok := t.(*types.Array)
		if (ok && types.Identical(a.Elem(), elem)) || (e.setupScalar(id) && types.Identical(t, elem)) {
			r.slots = append(r.slots, id)
		}
	}
	return r
}

// All arrays that contain pointers go in the world. This lets the
// collector rewrite the contents even while the owner is suspended.
// The target of a stored pointer needs the same treatment.
func (e *emitter) planEdges(b *body) {
	for _, t := range e.types {
		if a, ok := t.(*types.Array); ok && pointerDepth(a.Elem()) > 0 {
			e.edges = true
		}
	}
	for _, ins := range b.code {
		switch x := ins.(type) {
		case *ssa.Store:
			if _, ptr := x.Val.Type().(*types.Pointer); ptr && b.views[x.Addr] == nil {
				e.edges = true
				e.publish(b, x.Val)
			}
		case *ssa.Alloc:
			t := x.Type().(*types.Pointer).Elem()
			if a, ok := t.(*types.Array); ok {
				t = a.Elem()
			}
			if pointerDepth(t) > 0 || e.node(t) {
				e.edges = true
				e.publish(b, x)
			}
		case *ssa.MakeSlice:
			if pointerDepth(x.Type().Underlying().(*types.Slice).Elem()) > 0 {
				e.edges = true
				e.publish(b, x)
			}
		case *ssa.Call:
			if builtin(x) == "append" && pointerDepth(x.Type().Underlying().(*types.Slice).Elem()) > 0 {
				e.edges = true
				e.publish(b, x)
			}
		}
	}
}

// Cursor fields also have integer type. They are implementation
// details and cannot be the target of an application pointer.
func (e *emitter) setupScalar(id int) bool {
	return id < e.setupFields && scalar(e.types[id])
}

func (l *layout) storeEdge(b *body, x *ssa.Store, arg func(ssa.Value) string) string {
	if c, ok := x.Val.(*ssa.Const); ok && c.IsNil() {
		return pattern("@addrSSA{}")
	}
	if id, ok := b.captures[x.Val]; ok {
		if ptr, ok := x.Val.Type().(*types.Pointer); ok && scalar(ptr.Elem()) {
			return Fragment("@packSSA(@addrSSA{base:%d})", id)
		}
	}
	r, ok := l.refs[x.Val]
	if !ok {
		fail(b.fn, x, "unknown pointer element source")
	}
	for _, id := range r.slots {
		if id >= l.shared {
			fail(b.fn, x, "private backing escapes through pointer element")
		}
	}
	return pattern("@packSSA(a") + arg(x.Val) + ")"
}

// An array of *T can contain an address into any published array of T.
// Relocation rewrites its entries, so sparse element tracking is unsafe.
func (e *emitter) traced(id int) bool {
	for _, slot := range e.sites {
		if pointsInto(e.types[id], slot.elem) {
			return true
		}
	}
	return false
}

func pointsInto(t, elem types.Type) bool {
	a, ok := t.(*types.Array)
	if !ok {
		return false
	}
	p, ok := a.Elem().(*types.Pointer)
	return ok && types.Identical(p.Elem(), elem)
}
