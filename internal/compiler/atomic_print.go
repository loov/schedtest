package compiler

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// fmt prints a pointer inside another value, a function and a channel as an
// address, which differs between copies of the world. printing finds the
// operands that can hold one.

// printCall is a call of a printing function of fmt.
type printCall struct {
	call *ast.CallExpr
	args []foreignArg
	// texts reports whether every verb prints a value with an Error or
	// String method by calling it.
	texts bool
	// addresses reports whether a verb may be %p.
	addresses bool
	// wrap reports whether a verb may be %w, which only accepts an
	// error operand in Errorf.
	wrap, errorf bool
}

// printCall returns how fn formats the operands of call.
func (c *confinement) printCall(call *ast.CallExpr, fn *types.Func, id *ast.Ident) printCall {
	p := printCall{call: call, args: c.foreignArgs(call, fn, id), texts: true, errorf: fn.Name() == "Errorf"}
	if !strings.HasSuffix(fn.Name(), "f") {
		return p
	}
	// The format comes before the operands.
	var format constant.Value
	if at := fn.Signature().Params().Len() - 2; at < len(call.Args) {
		format = c.info.Types[call.Args[at]].Value
	}
	if format == nil || format.Kind() != constant.String {
		p.texts, p.addresses, p.wrap = false, true, true
		return p
	}
	text := constant.StringVal(format)
	for {
		_, after, found := strings.Cut(text, "%")
		if !found {
			return p
		}
		verb := strings.TrimLeft(after, "+-# 0123456789.*[]")
		if verb == "" {
			return p
		}
		if strings.Contains(after[:len(after)-len(verb)], "#") || !strings.ContainsRune("vswqxXT%", rune(verb[0])) {
			p.texts = false
		}
		switch verb[0] {
		case 'p':
			p.addresses = true
		case 'w':
			p.wrap = true
		}
		text = verb[1:]
	}
}

// printed checks the operands of every call that prints. It runs after the
// other checks, which record the types that an interface may hold.
func (c *confinement) printed() {
	for _, p := range c.prints {
		for _, arg := range p.args {
			w := printing{confinement: c, printCall: p, seen: map[printedValue]bool{}}
			if w.address(printedValue{typ: arg.typ, top: true}) {
				c.refuse(p.call, "this may print an address")
			}
		}
	}
}

// printing looks for addresses in one operand.
type printing struct {
	*confinement
	printCall
	seen map[printedValue]bool
}

// printedValue is a value inside an operand. fmt calls no methods on a
// hidden one, which it got from an unexported field.
type printedValue struct {
	typ         types.Type
	top, hidden bool
}

var errorInterface = types.Universe.Lookup("error").Type().Underlying().(*types.Interface)

// address reports whether fmt may print an address for v. It accepts the
// types that it knows to print as text.
func (w *printing) address(v printedValue) bool {
	v.typ = types.Unalias(v.typ)
	if w.seen[v] {
		return false
	}
	w.seen[v] = true
	if param, ok := v.typ.(*types.TypeParam); ok {
		return slices.ContainsFunc(w.typeArgs, func(t types.Type) bool {
			return implements(types.NewMethodSet(t), param.Constraint().Underlying().(*types.Interface)) &&
				w.address(printedValue{t, v.top, v.hidden})
		})
	}
	// An invalid %w prints the operand with all methods disabled,
	// including Format and methods on nested fields.
	if v.top && w.wrap && (!w.errorf || !types.Implements(v.typ, errorInterface)) {
		// Check an interface with each of its concrete operands below.
		v.hidden = !types.IsInterface(v.typ)
	} else if !v.hidden && !(v.top && w.addresses) && w.prints(v.typ) {
		// fmt handles %p before calling Format, even for a Formatter.
		return false
	}
	in := func(t types.Type) bool { return w.address(printedValue{typ: t, hidden: v.hidden}) }
	switch u := v.typ.Underlying().(type) {
	case *types.Basic:
		return u.Kind() == types.UnsafePointer
	case *types.Interface:
		if types.NewMethodSet(v.typ).Lookup(nil, "Error") != nil {
			return true // other packages make errors too, usually pointers
		}
		return slices.ContainsFunc(slices.Concat(w.held, w.typeArgs), func(t types.Type) bool {
			return implements(types.NewMethodSet(t), u) && w.address(printedValue{t, v.top, v.hidden})
		})
	case *types.Pointer:
		if !v.top || w.addresses {
			return true
		}
		switch types.Unalias(u.Elem()).Underlying().(type) {
		case *types.Struct, *types.Array, *types.Slice, *types.Map:
			return in(u.Elem())
		}
		return true
	case *types.Slice:
		return v.top && w.addresses || in(u.Elem())
	case *types.Array:
		return in(u.Elem())
	case *types.Map:
		if v.top && w.addresses || in(u.Key()) || in(u.Elem()) {
			return true
		}
		if !safeMapOperand(u.Key(), true) {
			w.refuse(w.call, "fmt may print map keys in random order")
		}
		return false
	case *types.Struct:
		for f := range u.Fields() {
			// The exported fields of an embedded struct are not hidden
			// even if the struct is.
			inner := printedValue{typ: f.Type(), hidden: v.hidden || !f.Exported()}
			if st, ok := f.Type().Underlying().(*types.Struct); ok && f.Embedded() && !f.Exported() && !v.hidden {
				for f := range st.Fields() {
					if w.address(printedValue{typ: f.Type(), hidden: !f.Exported()}) {
						return true
					}
				}
				continue
			}
			if w.address(inner) {
				return true
			}
		}
		return false
	}
	return true
}

// prints reports whether fmt calls a method to print a value of type t.
func (w *printing) prints(t types.Type) bool {
	methods := types.NewMethodSet(t)
	if m := methods.Lookup(nil, "Format"); m != nil {
		fn, ok := m.Obj().(*types.Func)
		if ok && w.formatter(fn) {
			return true
		}
	}
	return w.texts && !w.addresses && printsItself(methods)
}

// formatter reports whether fn has the signature of fmt.Formatter.
func (c *confinement) formatter(fn *types.Func) bool {
	params := fn.Signature().Params()
	if params.Len() != 2 || fn.Signature().Results().Len() != 0 || !types.Identical(params.At(1).Type(), types.Typ[types.Rune]) {
		return false
	}
	named, ok := types.Unalias(params.At(0).Type()).(*types.Named)
	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == "fmt" && named.Obj().Name() == "State"
}

// blank reports whether x is the blank identifier.
func blank(x ast.Expr) bool {
	id, ok := x.(*ast.Ident)
	return ok && id.Name == "_"
}

// hold records the type of x if the code around it may store x in an
// interface. The list names the places that do not.
func (c *confinement) hold(x ast.Expr, stack []ast.Node) {
	tv := c.info.Types[x]
	if !tv.IsValue() || tv.Type == nil || slices.Contains(c.held, tv.Type) {
		return
	}
	x, stack = outerParens(x, stack)
	plain := func(t types.Type) bool { return t != nil && !types.IsInterface(t) }
	switch parent := stack[len(stack)-1].(type) {
	case *ast.SelectorExpr, *ast.StarExpr, *ast.IndexExpr, *ast.IndexListExpr, *ast.SliceExpr, *ast.UnaryExpr, *ast.BinaryExpr,
		*ast.TypeAssertExpr, *ast.ExprStmt, *ast.IncDecStmt, *ast.IfStmt, *ast.ForStmt, *ast.SwitchStmt, *ast.CaseClause:
		if index, ok := parent.(*ast.IndexExpr); !ok || index.X == x || plain(tv.Type) && basicValue(tv.Type) {
			return
		}
	case *ast.RangeStmt:
		for _, to := range []ast.Expr{parent.Key, parent.Value} {
			if to != nil && parent.Tok == token.ASSIGN && !blank(to) && !plain(c.info.TypeOf(to)) {
				c.refuse(to, "loop into an interface variable")
			}
		}
		return
	case *ast.AssignStmt:
		to := parent.Lhs
		if at := slices.Index(parent.Rhs, x); at < 0 {
			return
		} else if len(parent.Lhs) == len(parent.Rhs) {
			to = to[at : at+1]
		}
		if !slices.ContainsFunc(to, func(to ast.Expr) bool { return !blank(to) && !plain(c.info.TypeOf(to)) }) {
			return
		}
	case *ast.CompositeLit:
		t := pointee(c.info.TypeOf(parent)).Underlying()
		if elem, ok := t.(interface{ Elem() types.Type }); ok && plain(elem.Elem()) {
			return
		}
		if st, ok := t.(*types.Struct); ok && plain(st.Field(slices.Index(parent.Elts, x)).Type()) {
			return
		}
	case *ast.KeyValueExpr:
		if field, ok := parent.Key.(*ast.Ident); ok && parent.Value == x {
			if v, ok := c.info.Uses[field].(*types.Var); ok && v.IsField() && plain(v.Type()) {
				return
			}
		}
	case *ast.CallExpr:
		if parent.Fun == x {
			return
		}
		if to := c.info.Types[parent.Fun]; to.IsType() && plain(to.Type) {
			return
		}
		if sig, ok := c.info.TypeOf(parent.Fun).(*types.Signature); ok && sig.Params().Len() > 0 {
			at := min(slices.Index(parent.Args, x), sig.Params().Len()-1)
			t := sig.Params().At(at).Type()
			if slice, ok := t.Underlying().(*types.Slice); ok && sig.Variadic() && at == sig.Params().Len()-1 && !parent.Ellipsis.IsValid() {
				t = slice.Elem()
			}
			if _, tuple := tv.Type.(*types.Tuple); !tuple && plain(t) {
				return
			}
		}
	}
	if tuple, ok := tv.Type.(*types.Tuple); ok {
		for v := range tuple.Variables() {
			c.held = append(c.held, v.Type())
		}
		return
	}
	c.held = append(c.held, tv.Type)
}
