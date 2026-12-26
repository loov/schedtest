package contract

import (
	"go/ast"
	"go/token"
	"go/types"
)

// fromOutside reports whether x names a parameter or a field that code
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
	if v.IsField() {
		return v.Exported()
	}
	if v.Kind() != types.ParamVar && v.Kind() != types.RecvVar {
		return false
	}
	if c.open == nil {
		c.open = map[token.Pos]bool{}
		for _, fn := range c.decls {
			if !fn.Name.IsExported() {
				continue
			}
			for _, list := range []*ast.FieldList{fn.Recv, fn.Type.Params} {
				if list == nil {
					continue
				}
				for _, field := range list.List {
					for _, name := range field.Names {
						c.open[name.Pos()] = true
					}
				}
			}
		}
	}
	return c.open[v.Pos()] || len(c.values[v.Pos()])+len(c.elements[v.Pos()]) == 0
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
