package contract

import (
	"go/ast"
	"go/token"
	"go/types"
)

// fromOutside reports whether x names a variable that code
// outside the package can set, whatever this package assigns to it.
func (c *Rewriter) fromOutside(x ast.Expr) bool {
	id, ok := x.(*ast.Ident)
	if sel, field := x.(*ast.SelectorExpr); field {
		id, ok = sel.Sel, true
	}
	if !ok {
		return false
	}
	v, ok := c.info.Uses[id].(*types.Var)
	if !ok {
		return false
	}
	if v.IsField() || v.Kind() == types.PackageVar {
		return v.Exported()
	}
	if v.Kind() != types.ParamVar && v.Kind() != types.RecvVar {
		return false
	}
	if c.open == nil {
		c.open = c.openParameters()
	}
	return c.open[v.Pos()] || len(c.values[v.Pos()])+len(c.elements[v.Pos()]) == 0
}

// A private method can escape as a method value, for example when an
// exported helper returns it. Trust local callers only if the function
// appears exclusively in calls or in aliases used only for calls.
func (c *Rewriter) openParameters() map[token.Pos]bool {
	open := map[token.Pos]bool{}
	mark := func(list *ast.FieldList) {
		if list != nil {
			for _, field := range list.List {
				for _, name := range field.Names {
					open[name.Pos()] = true
				}
			}
		}
	}
	expose := func(fn *ast.FuncDecl) {
		mark(fn.Recv)
		mark(fn.Type.Params)
	}
	for _, fn := range c.decls {
		if fn.Name.IsExported() {
			expose(fn)
		}
	}
	for x := range c.escapingFunctions() {
		if lit, ok := x.(*ast.FuncLit); ok {
			mark(lit.Type.Params)
			continue
		}
		fn := c.info.Uses[x.(*ast.Ident)].(*types.Func)
		if decl := c.decls[fn.Pos()]; decl != nil {
			expose(decl)
		} else if recv := fn.Signature().Recv(); recv != nil && types.IsInterface(recv.Type()) {
			c.implementations(fn, func(decl *ast.FuncDecl, _ *types.Signature) { expose(decl) })
		}
	}
	return open
}

// escapingFunctions collects uses of private functions as values. A
// collection callback gets its arguments from the operation itself.
// A local alias used only in those positions or as a callee stays local.
func (c *Rewriter) escapingFunctions() map[ast.Expr]bool {
	used := map[ast.Expr]bool{}
	for _, file := range c.files {
		called := map[ast.Expr]bool{}
		aliases := map[token.Pos]bool{}
		for node := range ast.Preorder(file) {
			switch n := node.(type) {
			case *ast.CallExpr:
				called[functionName(n.Fun)] = true
				op := c.collectionTarget(n.Fun)
				for i, arg := range n.Args {
					if op == pullOp || op.invokes(i, len(n.Args)) {
						called[functionName(arg)] = true
					}
				}
			case *ast.FuncLit:
				if !called[n] {
					used[n] = true
				}
			case *ast.Ident:
				switch obj := c.info.Uses[n].(type) {
				case *types.Func:
					if obj.Pkg() == c.pkg && !obj.Exported() && !called[n] {
						used[n] = true
					}
				case *types.Var:
					if _, ok := obj.Type().Underlying().(*types.Signature); ok && obj.Kind() == types.LocalVar {
						aliases[obj.Pos()] = aliases[obj.Pos()] || !called[n]
					}
				}
			}
		}
		for pos, escapes := range aliases {
			if !escapes {
				for _, b := range c.values[pos] {
					if b.initial {
						delete(used, functionName(b.x))
					}
				}
			}
		}
	}
	return used
}

// functionName returns the identifier or literal of a direct call.
func functionName(x ast.Expr) ast.Expr {
	x = ast.Unparen(x)
	switch inst := x.(type) {
	case *ast.IndexExpr:
		x = ast.Unparen(inst.X)
	case *ast.IndexListExpr:
		x = ast.Unparen(inst.X)
	}
	if sel, ok := x.(*ast.SelectorExpr); ok {
		return sel.Sel
	}
	return x
}

// heldType reports whether a package variable can lead to a value that a
// variable of type t gives access to.
func (c *Rewriter) heldType(t types.Type) bool {
	if held, ok := c.held[t]; ok {
		return held
	}
	seen := map[types.Type]bool{}
	var visit func(types.Type) bool
	visit = func(t types.Type) bool {
		if seen[t] {
			return false
		}
		seen[t] = true
		switch u := t.Underlying().(type) {
		case *types.Tuple:
			for v := range u.Variables() {
				if visit(v.Type()) {
					return true
				}
			}
		case *types.Map:
			return visit(u.Key()) || visit(u.Elem())
		case elementType:
			return visit(u.Elem())
		case *types.Signature:
			return visit(u.Results())
		case *types.Interface:
			return c.packageHolds(isLock)
		case *types.Struct:
			n, named := types.Unalias(t).(*types.Named)
			return c.packageHolds(func(other types.Type) bool {
				if m, ok := types.Unalias(other).(*types.Named); ok && named {
					return m.Origin() == n.Origin() // the arguments may be parameters
				}
				return types.Identical(t, other)
			})
		}
		return false
	}
	if c.held == nil {
		c.held = map[types.Type]bool{}
	}
	c.held[t] = visit(t)
	return c.held[t]
}

// packageHolds reports whether a package variable can lead to a value
// whose type match accepts, through any number of references. The value of
// an interface can have any type of the package that fits.
func (c *Rewriter) packageHolds(match func(types.Type) bool) bool {
	type key struct {
		t      types.Type
		hidden bool
	}
	seen := map[key]bool{}
	scope := c.pkg.Scope()
	// hidden is set for the unexported parts of a type from another
	// package. The locks there guard nothing here.
	var visit func(t types.Type, hidden bool) bool
	visit = func(t types.Type, hidden bool) bool {
		named, _ := types.Unalias(t).(*types.Named)
		foreign := false
		if named != nil {
			foreign = named.Obj().Pkg() != c.pkg
			hidden = hidden && foreign
		}
		if seen[key{t, hidden}] {
			return false
		}
		seen[key{t, hidden}] = true
		if !hidden && match(t) {
			return true
		}
		if foreign {
			for arg := range named.TypeArgs().Types() {
				if visit(arg, false) {
					return true
				}
			}
		}
		switch u := t.Underlying().(type) {
		case *types.Basic:
			return u.Kind() == types.UnsafePointer && !hidden
		case *types.Interface:
			if u.NumMethods() == 0 {
				return true
			}
			for _, name := range scope.Names() {
				obj, ok := scope.Lookup(name).(*types.TypeName)
				if !ok || obj.IsAlias() || types.IsInterface(obj.Type()) {
					continue
				}
				if c.mayImplement(obj.Type().(*types.Named), u) && visit(obj.Type(), false) {
					return true
				}
			}
		case *types.Struct:
			for f := range u.Fields() {
				if visit(f.Type(), hidden || foreign && !f.Exported()) {
					return true
				}
			}
		case *types.Map:
			return visit(u.Key(), hidden) || visit(u.Elem(), hidden)
		case elementType:
			return visit(u.Elem(), hidden)
		case *types.Signature:
			for v := range u.Results().Variables() {
				if visit(v.Type(), hidden) {
					return true
				}
			}
		}
		return false
	}
	for _, name := range scope.Names() {
		if v, ok := scope.Lookup(name).(*types.Var); ok && visit(v.Type(), false) {
			return true
		}
	}
	return false
}

// mayImplement reports whether t, a pointer to it or, if it is generic, an
// instance can implement iface.
func (c *Rewriter) mayImplement(t *types.Named, iface *types.Interface) bool {
	if t.TypeParams().Len() == 0 {
		return types.Implements(types.NewPointer(t), iface)
	}
	for m := range iface.Methods() {
		obj, _, _ := types.LookupFieldOrMethod(t, true, m.Pkg(), m.Name())
		if _, ok := obj.(*types.Func); !ok {
			return false
		}
	}
	return true
}
