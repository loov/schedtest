package compiler

import (
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

type storage uint8

const (
	literal storage = iota
	shared
	private
)

// Bind operands before printing them. Two calls to the same helper share
// go/types objects but need separate storage for locals.
type operand struct {
	typ  types.Type
	kind storage
	name string
	op   token.Token
	x, y *operand
}

func sharedType(t types.Type) bool {
	if a, ok := t.(*types.Array); ok {
		return scalar(a.Elem())
	}
	return scalar(t)
}

func (p *program) expr(x ast.Expr) *operand {
	v := &operand{typ: p.info.TypeOf(x)}
	switch e := ast.Unparen(x).(type) {
	case *ast.BasicLit:
		v.name = e.Value
		return v
	case *ast.Ident:
		binding := p.identity(e)
		switch {
		case strings.HasPrefix(binding, "w."):
			v.kind = shared
			v.name = binding[2:]
			return v
		case strings.HasPrefix(binding, "f."):
			v.kind = private
			v.name = binding[2:]
			return v
		}
		if obj := p.info.ObjectOf(e); obj == types.Universe.Lookup("true") || obj == types.Universe.Lookup("false") {
			v.name = e.Name
			return v
		}
	case *ast.SelectorExpr:
		if p.identity(e.X) == "w" && sharedType(v.typ) {
			v.kind = shared
			v.name = e.Sel.Name
			return v
		}
	case *ast.CallExpr:
		if p.builtin(e, "len") || p.builtin(e, "cap") {
			v.op = token.LPAREN
			v.name = e.Fun.(*ast.Ident).Name
			v.x = p.expr(e.Args[0])
			if _, ok := v.x.typ.(*types.Chan); ok && v.name == "len" {
				p.fail(e, "len of channel can observe a native handoff and is unsupported")
			}
			return v
		}
	case *ast.IndexExpr:
		switch p.info.TypeOf(e.X).(type) {
		case *types.Array, *types.Slice:
			v.op = token.LBRACK
			v.x = p.expr(e.X)
			v.y = p.expr(e.Index)
			if v.x.kind == shared {
				return v
			}
		}
	case *ast.BinaryExpr:
		if _, ok := p.info.TypeOf(e.X).(*types.Chan); ok {
			p.fail(e, "channel identity comparisons are unsupported")
		}
		v.op = e.Op
		v.x = p.expr(e.X)
		v.y = p.expr(e.Y)
		return v
	case *ast.UnaryExpr:
		switch e.Op {
		case token.ADD, token.SUB, token.NOT, token.XOR:
			v.op = e.Op
			v.x = p.expr(e.X)
			return v
		}
	}
	p.fail(x, "unsupported expression or untracked state")
	return nil
}

func (v *operand) render(frame map[string]bool) string {
	switch v.kind {
	case shared:
		return "w." + v.name
	case private:
		if frame[v.name] {
			return "f." + v.name
		}
		return "t." + v.name
	}
	if v.x == nil {
		return v.name
	}
	x := v.x.render(frame)
	if v.op == token.LPAREN {
		_, channel := v.x.typ.(*types.Chan)
		if _, ok := v.x.typ.(*types.Slice); ok || channel {
			if v.name == "len" {
				return x + ".N"
			}
			return "len(" + x + ".Data)"
		}
		return v.name + "(" + x + ")"
	}
	if v.y == nil {
		return v.op.String() + "(" + x + ")"
	}
	y := v.y.render(frame)
	if v.op == token.LBRACK {
		if _, ok := v.x.typ.(*types.Slice); ok {
			x += ".Data[:" + x + ".N]"
		}
		return x + "[" + y + "]"
	}
	return "(" + x + " " + v.op.String() + " " + y + ")"
}

func (i *instruction) read(v *operand) {
	if v == nil {
		return
	}
	switch v.kind {
	case shared:
		i.reads = append(i.reads, v.name)
	case private:
		i.live[v.name] = true
	}
	i.read(v.x)
	i.read(v.y)
}

func (i *instruction) analyze() {
	i.live = map[string]bool{}
	i.read(i.condition)
	i.read(i.rhs)
	for _, c := range i.cases {
		i.read(c.value)
	}
	if i.target == nil {
		return
	}
	dst := i.target
	if dst.op == token.LBRACK {
		i.read(dst.y)
		dst = dst.x
	}
	if dst.kind == shared {
		i.write = dst.name
	} else {
		i.def = dst.name
	}
	if i.op != token.ASSIGN || i.appendValue {
		i.read(dst)
	}
}

func (i *instruction) render(frame map[string]bool) {
	if i.condition != nil {
		i.test = i.condition.render(frame)
	}
	if i.target == nil {
		return
	}
	lhs := i.target.render(frame)
	if i.appendValue {
		i.stmt = lhs + ".append(" + i.rhs.render(frame) + ")"
		return
	}
	if i.rhs == nil {
		i.stmt = lhs + i.op.String()
		return
	}
	i.stmt = lhs + " " + i.op.String() + " " + i.rhs.render(frame)
}
