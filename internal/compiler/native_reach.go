package compiler

import (
	"go/ast"
	"go/types"
	"slices"
)

// nativeReach finds the code that may run a native method, one that takes
// its lock on entry. It follows every mention of a function of the package
// rather than calls only, so it needs no flow analysis. It does not see
// calls that another package makes through reflection.
type nativeReach struct {
	*source
	declared []*types.Func   // methods of the package in source order
	methods  []*types.Func   // the native ones
	values   []functionValue // functions that a variable can hold
}

// functionValue is a function literal or the name of a function outside of
// a call.
type functionValue struct {
	node ast.Expr
	sig  *types.Signature
	into *types.Var // the field of another package that holds it, or nil
}

// nativeReach collects the native methods and function values of the
// package.
func (s *source) nativeReach() *nativeReach {
	r := &nativeReach{source: s}
	for fn := range s.functions {
		if fn.Signature().Recv() != nil {
			r.declared = append(r.declared, fn)
		}
	}
	slices.SortFunc(r.declared, func(a, b *types.Func) int { return int(a.Pos() - b.Pos()) })
	for _, fn := range r.declared {
		if s.locksOnEntry(s.functions[fn]) {
			r.methods = append(r.methods, fn)
		}
	}
	for _, file := range s.files {
		if s.generated[file] {
			continue
		}
		ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
			value, ok := n.(ast.Expr)
			if id, named := n.(*ast.Ident); named {
				_, ok = s.info.Uses[id].(*types.Func)
			} else if _, lit := n.(*ast.FuncLit); !lit {
				ok = false
			}
			if !ok {
				return true
			}
			// Widen a name to the expression with its receiver and type
			// arguments.
			at := len(stack) - 1
			for ; at > 0; at-- {
				if sel, ok := stack[at].(*ast.SelectorExpr); ok && sel.Sel == value {
					value = sel
				} else if index, ok := stack[at].(*ast.IndexExpr); ok && index.X == value {
					value = index
				} else if index, ok := stack[at].(*ast.IndexListExpr); ok && index.X == value {
					value = index
				} else if paren, ok := stack[at].(*ast.ParenExpr); ok {
					value = paren
				} else {
					break
				}
			}
			v := functionValue{node: n.(ast.Expr)}
			if v.sig, ok = s.info.TypeOf(value).(*types.Signature); !ok {
				return true
			}
			switch parent := stack[at].(type) {
			case *ast.CallExpr:
				if parent.Fun == value || s.keeps(parent) {
					return true
				}
			case *ast.AssignStmt:
				if i := slices.Index(parent.Rhs, value); i >= 0 && len(parent.Lhs) == len(parent.Rhs) {
					if sel, ok := ast.Unparen(parent.Lhs[i]).(*ast.SelectorExpr); ok {
						v.into = s.foreignField(sel.Sel)
					}
				}
			case *ast.KeyValueExpr:
				if key, ok := parent.Key.(*ast.Ident); ok {
					v.into = s.foreignField(key)
				}
			}
			r.values = append(r.values, v)
			return true
		})
	}
	return r
}

// keeps reports whether call passes its arguments to another package that
// returns no function, such as t.Cleanup.
func (s *source) keeps(call *ast.CallExpr) bool {
	fn, ok := callee(s.info, call.Fun)
	if !ok || fn.Pkg() == s.pkg {
		return false
	}
	for v := range fn.Signature().Results().Variables() {
		switch v.Type().Underlying().(type) {
		case *types.Signature, *types.Interface:
			return false
		}
	}
	return true
}

// foreignField returns the struct field of another package that id names,
// or nil.
func (s *source) foreignField(id *ast.Ident) *types.Var {
	if v, ok := s.info.Uses[id].(*types.Var); ok && v.IsField() && v.Pkg() != s.pkg {
		return v
	}
	return nil
}

// within returns a native method that the code in root may run, or nil.
func (r *nativeReach) within(root ast.Node) *types.Func {
	return r.search(root, map[ast.Node]bool{})
}

func (r *nativeReach) search(root ast.Node, seen map[ast.Node]bool) (found *types.Func) {
	if seen[root] {
		return nil
	}
	seen[root] = true
	ast.Inspect(root, func(n ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok && r.actorParam(lit) != nil && r.rewrites(lit) {
			return false // the overlay checks this actor on its own
		}
		if found == nil && n != nil {
			found = r.from(n, seen)
		}
		return found == nil
	})
	return found
}

// rewrites reports whether n is in a file that gets native wrappers.
func (s *source) rewrites(n ast.Node) bool {
	return slices.ContainsFunc(s.files, func(f *ast.File) bool {
		return f.FileStart <= n.Pos() && n.Pos() < f.FileEnd && nativeFile(f)
	})
}

// from returns a native method that n itself may run, leaving out its
// children.
func (r *nativeReach) from(n ast.Node, seen map[ast.Node]bool) *types.Func {
	switch n := n.(type) {
	case *ast.Ident:
		switch obj := r.info.Uses[n].(type) {
		case *types.Func:
			return r.function(obj.Origin(), seen)
		case *types.Var:
			return r.held(obj.Type(), obj, seen)
		}
		return nil
	case *ast.CallExpr:
		if fn, ok := callee(r.info, n.Fun); ok && fn.Pkg() != r.pkg {
			// Another package can call the methods of an argument.
			for v := range fn.Signature().Params().Variables() {
				if iface, ok := v.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if method := r.function(m, seen); method != nil {
							return method
						}
					}
				}
			}
		}
	case *ast.IndexExpr:
		if _, ok := callee(r.info, n.X); ok {
			return nil // type arguments of a generic function
		}
	case *ast.TypeAssertExpr, *ast.UnaryExpr:
	default:
		return nil
	}
	if x := n.(ast.Expr); r.info.Types[x].IsValue() {
		return r.held(r.info.TypeOf(x), nil, seen)
	}
	return nil
}

// function returns the native method that a call of fn may run. A call
// through an interface can select every native method of that name.
func (r *nativeReach) function(fn *types.Func, seen map[ast.Node]bool) *types.Func {
	if recv := fn.Signature().Recv(); recv != nil && types.IsInterface(recv.Type()) {
		for _, m := range r.declared {
			if m.Name() == fn.Name() && sameArity(m.Signature(), fn.Signature()) {
				if method := r.function(m, seen); method != nil {
					return method
				}
			}
		}
		return nil
	}
	if slices.Contains(r.methods, fn) {
		return fn
	}
	if decl := r.functions[fn]; decl != nil && decl.Body != nil {
		return r.search(decl.Body, seen)
	}
	return nil
}

// held returns the native method that a function of type t may run when a
// variable or an expression supplies it.
func (r *nativeReach) held(t types.Type, v *types.Var, seen map[ast.Node]bool) *types.Func {
	sig, ok := t.Underlying().(*types.Signature)
	if !ok {
		return nil
	}
	for _, value := range r.values {
		if value.into != nil && value.into != v || !sameArity(value.sig, sig) {
			continue
		}
		if m := r.search(value.node, seen); m != nil {
			return m
		}
	}
	return nil
}

// sameArity compares only the number of parameters and results, because a
// generic function names its types differently.
func sameArity(a, b *types.Signature) bool {
	return a.Params().Len() == b.Params().Len() && a.Results().Len() == b.Results().Len()
}

// nativeName names a native method and its position for a diagnostic.
func (s *source) nativeName(method *types.Func) string {
	return types.TypeString(pointee(method.Signature().Recv().Type()), func(*types.Package) string { return "" }) + "." + method.Name() + " (" + s.position(s.functions[method]) + ")"
}
