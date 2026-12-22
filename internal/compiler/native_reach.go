package compiler

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// nativeReach finds the functions of the package that synchronize, by
// themselves or through another one. A direct call of such a method gets a
// step. The search follows every mention of a function rather than calls
// only, so it needs no flow analysis. It does not see the source of other
// packages or calls that they make through reflection.
type nativeReach struct {
	*source
	declared []*types.Func   // methods of the package in source order
	values   []functionValue // functions that a variable can hold
}

// syncOp ranks what an operation does to other goroutines.
type syncOp int

const (
	noSync   syncOp = iota
	releases        // only unlocks
	syncs           // blocks, wakes others or accesses shared data atomically
	locks           // enters a critical section
)

// reached describes the function with an operation that a search found.
// The zero value means that it found none.
type reached struct{ name string }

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
	var wrapped []functionValue // after the others, which name the code that runs
	for _, file := range s.files {
		if s.generated[file] {
			continue
		}
		ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
			value, ok := n.(ast.Expr)
			id, named := n.(*ast.Ident)
			if named {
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
				if fn, ok := s.info.Uses[id].(*types.Func); ok && parent.Fun == value && fn.Pkg() != nil && fn.Pkg().Path() == "sync" {
					// The function that sync.OnceFunc returns blocks.
					if v.sig, ok = s.info.TypeOf(parent).(*types.Signature); ok {
						wrapped = append(wrapped, v)
					}
					return true
				}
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
	r.values = append(r.values, wrapped...)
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

// operation returns what n does itself, leaving out its children and calls
// of functions with source.
func (s *source) operation(n ast.Node) syncOp {
	channel := func(x ast.Expr) bool {
		t := s.info.TypeOf(x)
		if t == nil {
			return false
		}
		_, ok := t.Underlying().(*types.Chan)
		return ok
	}
	switch n := n.(type) {
	case *ast.SendStmt, *ast.SelectStmt:
		return syncs
	case *ast.UnaryExpr:
		if n.Op == token.ARROW {
			return syncs
		}
	case *ast.RangeStmt:
		if channel(n.X) {
			return syncs
		}
	case *ast.CallExpr:
		if s.builtin(n, "close") || s.builtin(n, "len") && channel(n.Args[0]) {
			return syncs
		}
	case *ast.Ident:
		fn, _ := s.info.Uses[n].(*types.Func)
		if fn == nil || fn.Pkg() == nil {
			break
		}
		switch path := fn.Pkg().Path(); {
		case path == "sync/atomic":
			return syncs
		case path != "sync":
		case fn.Signature().Recv() == nil:
			if strings.HasPrefix(fn.Name(), "Once") {
				return syncs
			}
		case fn.Name() == "Unlock" || fn.Name() == "RUnlock":
			return releases
		case fn.Name() == "RLocker":
		case strings.HasSuffix(fn.Name(), "Lock"):
			return locks
		default:
			return syncs
		}
	}
	return noSync
}

// covered reports whether one step before a call of fn is enough, and
// otherwise names a function that fn runs without a step of its own. The
// step stands for the first operation of fn, which can be in a function that
// it calls once. Go decides about the rest of the body. That includes
// helpers that a method calls under its lock, but not another locking one.
func (r *nativeReach) covered(fn *types.Func, active map[*types.Func]bool) reached {
	decl := r.functions[fn]
	if active[fn] {
		return reached{r.nativeName(fn)}
	}
	active[fn] = true
	defer delete(active, fn)
	started, holds := false, false
	var bad reached
	r.each(decl.Body, func(n ast.Node, stack []ast.Node) {
		if bad.name != "" {
			return
		}
		if op := r.operation(n); op >= syncs {
			holds = holds || !started && op == locks
			started = true
			return
		}
		inner := r.from(n, syncs, map[ast.Node]bool{})
		if inner.name == "" {
			return
		}
		locking := r.from(n, locks, map[ast.Node]bool{})
		if started {
			if !holds || locking.name != "" {
				bad = inner
			}
			return
		}
		started, holds = true, locking.name != ""
		id, _ := n.(*ast.Ident)
		callee, _ := r.info.Uses[id].(*types.Func)
		once := callee != nil && r.functions[callee.Origin()] != nil && called(id, stack)
		for _, outer := range stack {
			switch outer.(type) {
			case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit, *ast.GoStmt:
				once = false
			}
		}
		if !once {
			bad = inner
		} else {
			bad = r.covered(callee.Origin(), active)
		}
	})
	return bad
}

// called reports whether id, with the given ancestors, names the function
// of a call.
func called(id *ast.Ident, stack []ast.Node) bool {
	x := ast.Expr(id)
	for i := len(stack) - 1; i >= 0; i-- {
		switch outer := stack[i].(type) {
		case *ast.SelectorExpr, *ast.ParenExpr, *ast.IndexExpr, *ast.IndexListExpr:
			x = outer.(ast.Expr)
		case *ast.CallExpr:
			return outer.Fun == x
		default:
			return false
		}
	}
	return false
}

// each calls visit for the nodes under root with their ancestors, leaving
// out actors that the overlay checks on their own.
func (r *nativeReach) each(root ast.Node, visit func(n ast.Node, stack []ast.Node)) {
	ast.PreorderStack(root, nil, func(n ast.Node, stack []ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok && r.actorParam(lit) != nil && r.rewrites(lit) {
			return false
		}
		visit(n, stack)
		return true
	})
}

// search finds an operation of at least the given rank that the code in
// root may run. name is the function that holds the code.
func (r *nativeReach) search(root ast.Node, name string, rank syncOp, seen map[ast.Node]bool) (found reached) {
	if seen[root] {
		return found
	}
	seen[root] = true
	r.each(root, func(n ast.Node, _ []ast.Node) {
		if found.name != "" {
			return
		}
		if r.operation(n) >= rank {
			found.name = name
			return
		}
		found = r.from(n, rank, seen)
	})
	return found
}

// rewrites reports whether n is in a file that gets native wrappers.
func (s *source) rewrites(n ast.Node) bool {
	return slices.ContainsFunc(s.files, func(f *ast.File) bool {
		return f.FileStart <= n.Pos() && n.Pos() < f.FileEnd && nativeFile(f)
	})
}

// from is search for the functions that n itself may run, leaving out its
// children.
func (r *nativeReach) from(n ast.Node, rank syncOp, seen map[ast.Node]bool) (found reached) {
	switch n := n.(type) {
	case *ast.Ident:
		switch obj := r.info.Uses[n].(type) {
		case *types.Func:
			return r.function(obj.Origin(), rank, seen)
		case *types.Var:
			return r.held(obj.Type(), obj, rank, seen)
		}
		return found
	case *ast.CallExpr:
		if fn, ok := callee(r.info, n.Fun); ok && fn.Pkg() != r.pkg {
			// Another package can call the methods of an argument.
			for v := range fn.Signature().Params().Variables() {
				if iface, ok := v.Type().Underlying().(*types.Interface); ok {
					for m := range iface.Methods() {
						if found = r.function(m, rank, seen); found.name != "" {
							return found
						}
					}
				}
			}
		}
	case *ast.IndexExpr:
		if _, ok := callee(r.info, n.X); ok {
			return found // type arguments of a generic function
		}
	case *ast.TypeAssertExpr, *ast.UnaryExpr:
	default:
		return found
	}
	if x := n.(ast.Expr); r.info.Types[x].IsValue() {
		return r.held(r.info.TypeOf(x), nil, rank, seen)
	}
	return found
}

// function is search for a call of fn. A call through an interface can
// select every method of that name.
func (r *nativeReach) function(fn *types.Func, rank syncOp, seen map[ast.Node]bool) (found reached) {
	if recv := fn.Signature().Recv(); recv != nil && types.IsInterface(recv.Type()) {
		for _, m := range r.declared {
			if m.Name() == fn.Name() && sameArity(m.Signature(), fn.Signature()) {
				if found = r.function(m, rank, seen); found.name != "" {
					return found
				}
			}
		}
		return found
	}
	if decl := r.functions[fn]; decl != nil && decl.Body != nil {
		return r.search(decl.Body, r.nativeName(fn), rank, seen)
	}
	return found
}

// held is search for a function of type t that a variable or an expression
// supplies.
func (r *nativeReach) held(t types.Type, v *types.Var, rank syncOp, seen map[ast.Node]bool) (found reached) {
	sig, ok := t.Underlying().(*types.Signature)
	if !ok || v != nil && r.foreign(v) {
		return found
	}
	for _, value := range r.values {
		if value.into != nil && value.into != v || !sameArity(value.sig, sig) {
			continue
		}
		if found = r.search(value.node, "the function at "+r.position(value.node), rank, seen); found.name != "" {
			return found
		}
	}
	return found
}

// foreign reports whether v only ever holds functions that other packages
// made, such as the cancel function of a context.
func (r *nativeReach) foreign(v *types.Var) bool {
	if v.IsField() || v.Parent() == r.pkg.Scope() {
		return false
	}
	writes, other := 0, 0
	r.inspect(func(n ast.Node, _ []ast.Node) {
		names := func(x ast.Expr) bool {
			id, ok := ast.Unparen(x).(*ast.Ident)
			return ok && r.info.ObjectOf(id) == v
		}
		switch n := n.(type) {
		case *ast.AssignStmt:
			if !slices.ContainsFunc(n.Lhs, names) {
				return
			}
			writes++
			call, ok := ast.Unparen(n.Rhs[0]).(*ast.CallExpr)
			if !ok || len(n.Rhs) != 1 {
				other++
				return
			}
			fn, ok := callee(r.info, call.Fun)
			if !ok || fn.Pkg() == nil || fn.Pkg() == r.pkg || slices.ContainsFunc(call.Args, func(x ast.Expr) bool {
				t := r.info.TypeOf(x)
				if t == nil {
					return true
				}
				_, ok := t.Underlying().(*types.Signature)
				return ok
			}) {
				other++
			}
		case *ast.ValueSpec:
			if len(n.Values) > 0 && slices.ContainsFunc(n.Names, func(id *ast.Ident) bool { return names(id) }) {
				other++
			}
		case *ast.UnaryExpr:
			if n.Op == token.AND && names(n.X) {
				other++
			}
		case *ast.RangeStmt:
			if n.Key != nil && names(n.Key) || n.Value != nil && names(n.Value) {
				other++
			}
		}
	})
	return writes > 0 && other == 0
}

// sameArity compares only the number of parameters and results, because a
// generic function names its types differently.
func sameArity(a, b *types.Signature) bool {
	return a.Params().Len() == b.Params().Len() && a.Results().Len() == b.Results().Len()
}

// nativeName names a function of the package and its position for a
// diagnostic.
func (s *source) nativeName(fn *types.Func) string {
	name := fn.Name()
	if recv := fn.Signature().Recv(); recv != nil {
		name = types.TypeString(pointee(recv.Type()), func(*types.Package) string { return "" }) + "." + name
	}
	return name + " (" + s.position(s.functions[fn]) + ")"
}
