package compiler

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

// basicValue accepts integer, boolean and string values, including named
// types.
func basicValue(t types.Type) bool {
	method, _ := scalarEncoding(t)
	return method != ""
}

// scalarEncoding returns the State method and conversion for a basic value.
func scalarEncoding(t types.Type) (method, cast string) {
	if b, ok := t.Underlying().(*types.Basic); ok {
		switch {
		case b.Info()&types.IsBoolean != 0:
			return "Bool", "bool"
		case b.Info()&types.IsInteger != 0:
			return "Uint64", "uint64"
		case b.Info()&types.IsString != 0:
			return "String", "string"
		}
	}
	return "", ""
}

// valueName records a type under the name used to spell it in generated code.
func (p *program) valueName(t types.Type) string {
	name := types.TypeString(t, p.qualify)
	p.values[name] = t
	p.useLayout(t)
	return name
}

// indexedRef stores an index so a copied world never points back into the old
// array. It checks bounds when taking the address even if the actor never uses
// it. Every other address would need storage of its own, so refuse it.
func (p *program) indexedRef(a *ast.AssignStmt) {
	if a.Tok != token.DEFINE || len(a.Lhs) != 1 {
		return
	}
	addr, ok := ast.Unparen(a.Rhs[0]).(*ast.UnaryExpr)
	if !ok || addr.Op != token.AND {
		return
	}
	const want = "expected a private int, bool or string, or a pointer to an element of an array field of the world"
	x, ok := ast.Unparen(addr.X).(*ast.IndexExpr)
	if !ok {
		p.fail(addr, want)
	}
	if _, ok := p.typeOf(x.X).Underlying().(*types.Array); !ok {
		p.fail(addr, want)
	}
	base := p.expr(x.X)
	if base.kind != shared {
		p.fail(addr, want)
	}
	id := a.Lhs[0].(*ast.Ident)
	obj := p.info.Defs[id]
	name := fmt.Sprintf("V%d_%sIndex", len(p.locals), id.Name)
	typ := p.typeOf(x.Index)
	if b, ok := typ.(*types.Basic); ok && b.Info()&types.IsUntyped != 0 {
		typ = types.Default(typ)
	}
	p.locals = append(p.locals, variable{name, p.valueName(typ)})
	p.refs[obj] = &operand{typ: p.typeOf(x), op: token.LBRACK, x: base, y: &operand{typ: typ, name: name, kind: private}}
}

// ref looks up an indexed reference bound to an identifier.
func (p *program) ref(x ast.Expr) *operand {
	if id, ok := ast.Unparen(x).(*ast.Ident); ok {
		return p.refs[p.info.ObjectOf(id)]
	}
	return nil
}

// invocation represents a call within one step. An atomic method can write any
// shared field.
type invocation struct {
	op            token.Token
	name          string
	args, results []*operand
}

// invocation binds a call's arguments and result destinations for later
// emission.
func (p *program) invocation(call *ast.CallExpr, lhs []ast.Expr) *invocation {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || p.identity(sel.X) != "w" {
		return nil
	}
	fn, _ := p.info.Uses[sel.Sel].(*types.Func)
	method := p.functions[fn]
	if method == nil || !p.atomic[method] && !marked(method.Doc, "atomic") {
		return nil
	}
	if p.controlled {
		p.fail(call, "atomic methods require a value world")
	}
	p.confined(method)
	inv := &invocation{name: sel.Sel.Name}
	for _, a := range call.Args {
		inv.args = append(inv.args, p.expr(a))
	}
	for _, x := range lhs {
		id, ok := ast.Unparen(x).(*ast.Ident)
		if ok && id.Name == "_" {
			p.fail(x, "atomic results cannot be blank; capture each one in a scalar local")
		}
		if !ok || !strings.HasPrefix(p.identity(id), "f.") {
			p.fail(x, "capture atomic results in scalar locals")
		}
		inv.results = append(inv.results, p.expr(x))
	}
	return inv
}

// render formats a call and its assignments using the chosen storage for each
// operand.
func (v *invocation) render(frame map[string]bool) string {
	list := func(xs []*operand) string {
		var out []string
		for _, x := range xs {
			out = append(out, x.render(frame))
		}
		return strings.Join(out, ",")
	}
	rhs := "w." + v.name + "(" + list(v.args) + ")"
	if len(v.results) == 0 {
		return rhs
	}
	op := v.op
	if op == token.DEFINE {
		op = token.ASSIGN
	}
	return list(v.results) + op.String() + rhs
}
