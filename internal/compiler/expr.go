package compiler

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

// storage distinguishes literals, shared fields and actor-local operands.
type storage uint8

const (
	literal storage = iota
	shared
	private
)

// operand binds an expression to one call site. Calls to the same helper share
// go/types objects but need separate storage for locals.
type operand struct {
	typ  types.Type
	kind storage
	name string
	op   token.Token
	x, y *operand
}

// walkValue visits each type stored by value once. A repeated pair of
// fields at each level would otherwise expand a small layout exponentially.
// Returning false stops the walk.
func walkValue(t types.Type, visit func(types.Type) bool) bool {
	seen := map[types.Type]bool{}
	var walk func(types.Type) bool
	walk = func(t types.Type) bool {
		if seen[t] {
			return true
		}
		seen[t] = true
		if !visit(t) {
			return false
		}
		switch u := t.Underlying().(type) {
		case *types.Array:
			return walk(u.Elem())
		case *types.Struct:
			for f := range u.Fields() {
				if !walk(f.Type()) {
					return false
				}
			}
		}
		return true
	}
	return walk(t)
}

// sharedType reports whether a value can be copied into shared state field by
// field.
func sharedType(t types.Type) bool {
	return walkValue(t, func(t types.Type) bool {
		switch u := t.Underlying().(type) {
		case *types.Array:
			return true
		case *types.Struct:
			for f := range u.Fields() {
				if f.Embedded() || f.Name() == "_" {
					return false
				}
			}
			return true
		}
		return basicValue(t)
	})
}

// expr binds an expression to the current helper's locals and the actor's
// shared fields.
func (p *program) expr(x ast.Expr) *operand {
	v := &operand{typ: p.typeOf(x)}
	if val := p.info.Types[x].Value; val != nil {
		// Print the value go/types folded for the whole constant expression.
		// Its operands may be floats or names a generated local could shadow.
		if basicValue(v.typ) && v.typ.Underlying().(*types.Basic).Info()&types.IsInteger != 0 {
			val = constant.ToInt(val)
		}
		switch val.Kind() {
		case constant.Int, constant.Bool, constant.String:
		default:
			p.fail(x, "unsupported constant")
		}
		v.name = val.ExactString()
		// A folded rune would default to int in an interface. A comparison
		// of typed constants is still an untyped bool.
		b, basic := v.typ.(*types.Basic)
		if basic && b.Kind() == types.Int32 || (!basic || b.Info()&types.IsUntyped == 0) && p.typedConstant(x) {
			v.name = p.valueName(v.typ) + "(" + v.name + ")"
		}
		return v
	}
	switch e := ast.Unparen(x).(type) {
	case *ast.Ident:
		if p.refs[p.info.ObjectOf(e)] != nil {
			p.fail(e, "indexed pointer can only be dereferenced")
		}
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
	case *ast.StarExpr:
		if ref := p.ref(e.X); ref != nil {
			return ref
		}
	case *ast.SelectorExpr:
		if p.identity(e.X) == "w" && sharedType(v.typ) {
			v.kind = shared
			v.name = e.Sel.Name
			return v
		}
		if sharedType(v.typ) {
			v.x = p.ref(e.X)
			if v.x == nil {
				v.x = p.expr(e.X)
			}
			v.op = token.PERIOD
			v.name = e.Sel.Name
			return v
		}
	case *ast.CallExpr:
		if p.info.Types[e.Fun].IsType() && basicValue(v.typ) && len(e.Args) == 1 {
			// typeOf removed aliases, but their definitions can select
			// a different conversion under another build tag.
			p.useType(p.info.TypeOf(e.Fun))
			v.name = p.valueName(v.typ)
			v.op = token.LPAREN
			v.x = p.expr(e.Args[0])
			return v
		}
		if p.builtin(e, "len") || p.builtin(e, "cap") {
			v.op = token.LPAREN
			v.name = ast.Unparen(e.Fun).(*ast.Ident).Name
			v.x = p.expr(e.Args[0])
			if _, ok := v.x.typ.Underlying().(*types.Chan); ok && v.name == "len" && !p.queued {
				p.fail(e, "len of channel can observe a native handoff and is unsupported")
			}
			return v
		}
	case *ast.IndexExpr:
		switch p.typeOf(e.X).Underlying().(type) {
		case *types.Array, *types.Slice:
			v.op = token.LBRACK
			v.x = p.expr(e.X)
			v.y = p.expr(e.Index)
			if v.x.kind == shared || v.x.op == token.PERIOD || v.x.op == token.LBRACK {
				return v
			}
		}
	case *ast.BinaryExpr:
		if _, ok := p.typeOf(e.X).Underlying().(*types.Chan); ok {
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

// typedConstant reports whether a constant expression names a typed
// constant, converts to a type or calls a built-in with a typed result, so
// its folded value needs the same conversion.
func (p *program) typedConstant(x ast.Expr) bool {
	typed := false
	ast.Inspect(x, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.Ident:
			switch obj := p.info.Uses[e].(type) {
			case *types.Const:
				if obj.Type().Underlying().(*types.Basic).Info()&types.IsUntyped == 0 {
					typed = true
				}
			case *types.Builtin:
				switch obj.Name() {
				case "len", "cap", "Sizeof", "Alignof", "Offsetof":
					typed = true
				}
			}
		case *ast.CallExpr:
			if p.info.Types[e.Fun].IsType() {
				typed = true
			}
		}
		return !typed
	})
	return typed
}

// render prints a bound operand using the frame for locals that survive
// suspension.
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
	if v.op == token.PERIOD {
		return x + "." + v.name
	}
	if v.op == token.LPAREN {
		_, channel := v.x.typ.Underlying().(*types.Chan)
		if _, ok := v.x.typ.Underlying().(*types.Slice); ok || channel {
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
		if _, ok := v.x.typ.Underlying().(*types.Slice); ok {
			x += ".Data[:" + x + ".N]"
		}
		return x + "[" + y + "]"
	}
	return "(" + x + " " + v.op.String() + " " + y + ")"
}

// read records the variables needed to evaluate an operand.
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

// analyze collects the instruction's inputs before liveness propagates across
// successors.
func (i *instruction) analyze() {
	i.live = map[string]bool{}
	if i.invoke != nil {
		for _, v := range i.invoke.results {
			if i.invoke.op != token.ASSIGN && i.invoke.op != token.DEFINE {
				i.read(v)
			} else {
				i.defs = append(i.defs, v.name)
			}
		}
		for _, v := range i.invoke.args {
			i.read(v)
		}
	}
	i.read(i.condition)
	i.read(i.rhs)
	for _, c := range i.cases {
		// A receive writes its target only when that case fires.
		if c.method == "send" {
			i.read(c.value)
		}
	}
	if i.target == nil {
		return
	}
	dst := i.target
	for dst.op == token.LBRACK || dst.op == token.PERIOD {
		i.read(dst.y)
		dst = dst.x
	}
	if dst.kind == shared {
		i.write = dst.name
	} else {
		i.defs = append(i.defs, dst.name)
	}
	if i.op != token.ASSIGN || i.appendValue {
		i.read(dst)
	}
}

// render formats the instruction once liveness has assigned storage to its
// operands.
func (i *instruction) render(frame map[string]bool) {
	if i.invoke != nil {
		i.stmt = i.invoke.render(frame)
		return
	}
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
	if i.bounds != nil {
		i.stmt += ";_=" + i.bounds.render(frame)
	}
}
