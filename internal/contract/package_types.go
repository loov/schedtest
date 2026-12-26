package contract

import "go/types"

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
