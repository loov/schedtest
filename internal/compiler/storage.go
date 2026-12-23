package compiler

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

// allocation reserves a stable backing array in every copied world. Its length
// can grow without moving previously returned indices.
type allocation struct {
	field, typ, elem string
	size, initial    int
	channel          bool
}

// builtin checks the callee's identity so a shadowed name cannot select a
// built-in.
func (s *source) builtin(call *ast.CallExpr, name string) bool {
	id, ok := ast.Unparen(call.Fun).(*ast.Ident)
	return ok && s.info.Uses[id] == types.Universe.Lookup(name)
}

// allocate records the bounds and element type of storage allocated during
// setup.
func (p *program) allocate(x *ast.AssignStmt) {
	if x.Tok != token.DEFINE || len(x.Lhs) != 1 || len(x.Rhs) != 1 {
		p.fail(x, "expected a bounded make declaration")
	}
	id, ok := x.Lhs[0].(*ast.Ident)
	if !ok || id.Name == "_" {
		p.fail(x, "expected a shared variable")
	}
	call, ok := x.Rhs[0].(*ast.CallExpr)
	if !ok || !p.builtin(call, "make") {
		p.fail(x, "expected make with constant bounds")
	}
	// bound reads a size argument. Group sizes have their own message in
	// count, which would be misleading here.
	bound := func(e ast.Expr) int {
		if v := p.info.Types[e].Value; v != nil && v.Kind() == constant.Int {
			if n, ok := constant.Int64Val(v); ok && n > 0 && n <= 1<<20 {
				return int(n)
			}
		}
		p.fail(e, "expected a positive constant allocation bound up to 1048576")
		return 0
	}
	a := allocation{field: id.Name, typ: fmt.Sprintf("%sStorage%d", p.world, len(p.allocations))}
	var typ types.Type
	if t := p.info.TypeOf(call); t != nil {
		typ = t.Underlying()
	}
	switch t := typ.(type) {
	case *types.Chan:
		if !scalar(t.Elem()) || !p.queued && len(call.Args) != 2 {
			p.fail(call, "expected buffered scalar channel")
		}
		a.channel = true
		if len(call.Args) == 2 && (!p.queued || p.info.Types[call.Args[1]].Value == nil || p.info.Types[call.Args[1]].Value.String() != "0") {
			a.size = bound(call.Args[1])
		}
		a.elem = t.Elem().String()
	case *types.Slice:
		if !scalar(t.Elem()) {
			p.fail(x, "expected scalar slice elements")
		}
		a.elem = t.Elem().String()
		a.size = bound(call.Args[len(call.Args)-1])
		if val := p.info.Types[call.Args[1]].Value; val == nil || val.String() != "0" {
			a.initial = bound(call.Args[1])
		}
	default:
		p.fail(call, "expected a bounded slice")
	}
	p.allocations = append(p.allocations, a)
	p.fields = append(p.fields, variable{a.field, a.typ})
	p.names[p.info.Defs[id]] = "w." + id.Name
}

// declare emits the backing storage for a bounded allocation.
func (a allocation) declare(b *bytes.Buffer) {
	if a.channel {
		a.declareChannel(b)
		return
	}
	fmt.Fprintf(b, "\n// %[1]s stores a bounded slice and its current length.\ntype %[1]s struct{Data [%d]%s; N int}\n", a.typ, a.size, a.elem)
	fmt.Fprintf(b, "\n// append adds a value or panics if it would exceed the allocation bound.\nfunc(v *%s) append(value %s){if v.N>=len(v.Data){panic(\"schedtest: allocation bound exceeded\")};v.Data[v.N]=value;v.N++}\n", a.typ, a.elem)
	fmt.Fprintf(b, "\n// encode records the length and only the occupied elements.\nfunc(v *%s) encode(s *schedtest.State){s.Int(v.N);for i:=range v.N{s.%s(v.Data[i])}}\n", a.typ, strings.ToUpper(a.elem[:1])+a.elem[1:])
}

// writeShared emits a shared field using its copyable representation.
func (p *program) writeShared(b *bytes.Buffer, v variable) {
	for _, a := range p.allocations {
		if a.field == v.name {
			fmt.Fprintf(b, "w.%s.encode(s)\n", v.name)
			return
		}
	}
	p.writeValue(b, "w", v)
}
