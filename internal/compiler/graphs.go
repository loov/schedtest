package compiler

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// The graph is closed over named nodes. In particular a node cannot
// point back into the arrays collected earlier by pointer depth.
func (e *emitter) node(t types.Type) bool {
	n, ok := t.(*types.Named)
	if !ok {
		return false
	}
	st, ok := n.Underlying().(*types.Struct)
	if !ok || st.NumFields() == 0 {
		return false
	}
	if e.nodeIndex(n) >= 0 {
		return true
	}
	// Record the type before following a recursive field. A failed
	// walk must also discard types that depend on this assumption.
	start := len(e.nodes)
	e.nodes = append(e.nodes, n)
	for i := range st.NumFields() {
		field := st.Field(i).Type()
		if scalar(field) {
			continue
		}
		if p, ok := field.(*types.Pointer); !ok || !e.node(p.Elem()) {
			e.nodes = e.nodes[:start]
			return false
		}
	}
	return true
}

// Only setup cells hold packed roots. Captured view descriptors
// follow the register convention and are moved separately.
func (e *emitter) nodeRoot(id int) bool {
	p, ok := e.types[id].(*types.Pointer)
	return id < e.setupFields && ok && e.nodeIndex(p.Elem()) >= 0
}

func (e *emitter) nodeIndex(t types.Type) int {
	return slices.IndexFunc(e.nodes, func(n *types.Named) bool { return types.Identical(n, t) })
}

func (e *emitter) nodeTypes() {
	for i, n := range e.nodes {
		e.line("type @node%dSSA struct{", i)
		st := n.Underlying().(*types.Struct)
		for j := range st.NumFields() {
			e.line("F%d %s", j, e.storedType(st.Field(j).Type()))
		}
		e.line("}")
	}
}

// A field address names the owner for access tracking only. Saving
// that address as a pointer would lose the field selection.
func (e *emitter) fieldOwner(b *body, x *ssa.FieldAddr) {
	p, ok := x.X.Type().(*types.Pointer)
	if !ok || e.nodeIndex(p.Elem()) < 0 {
		fail(b.fn, x, "unsupported field owner")
	}
	for _, use := range *x.Referrers() {
		switch u := use.(type) {
		case *ssa.DebugRef:
			continue
		case *ssa.Store:
			if u.Addr == x && u.Val != x {
				continue
			}
		case *ssa.UnOp:
			if u.Op == token.MUL && u.X == x {
				continue
			}
		}
		fail(b.fn, x, "escaping field address")
	}
}

// Copy each node at most once. An acyclic actor allocates at
// most one node per site, bounding both the work queue and each
// forwarding table. Entries hold the destination offset plus one.
func (e *emitter) graphCollector(nodes []*backing) {
	e.line("{var work [%d]@addrSSA;var head,tail int", len(nodes)*len(e.labels))
	for _, n := range nodes {
		id := n.id
		e.line("old%d:=s.W%d; clear(s.W%d[:]); s.W%d=0;var end%d [%d]@wordSSA", id, id, id, id+1, id, len(e.labels))
	}
	e.line("move:=func(a *@addrSSA){switch a.base{")
	for _, n := range nodes {
		id := n.id
		e.line("case %d:", id)
		e.line("end:=&end%d[a.off]", id)
		e.line("if *end==0{")
		e.line("dst:=s.W%d;s.W%d[dst]=old%d[a.off];s.W%d++", id+1, id, id, id+1)
		e.line("*end=@wordSSA(dst+1);work[tail]=@addrSSA{base:%d,off:@wordSSA(dst)};tail++}", id)
		e.line("a.off=*end-1")
	}
	e.line("}};edge:=func(p *@addrSSA){a:=@unpackSSA(*p);move(&a);*p=@packSSA(a)};_=edge")
}

func (e *emitter) scanNodes(nodes []*backing) {
	e.line("for head<tail{a:=work[head];head++;switch a.base{")
	for _, n := range nodes {
		e.line("case %d:", n.id)
		st := n.elem.Underlying().(*types.Struct)
		for i := range st.NumFields() {
			if _, ok := st.Field(i).Type().(*types.Pointer); ok {
				e.line("edge(&s.W%d[a.off].F%d)", n.id, i)
			}
		}
	}
	e.line("}}}")
}
