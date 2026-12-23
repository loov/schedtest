package contract

import (
	"go/ast"
	"go/token"
	"go/types"
	"golang.org/x/tools/go/types/typeutil"
)

// spawns reports whether fn runs its argument on another goroutine.
func spawns(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil {
		return false
	}
	pkg := fn.Pkg()
	for _, spawner := range []struct{ path, recv, name string }{
		{"sync", "WaitGroup", "Go"},
		{"time", "", "AfterFunc"},
		{"context", "", "AfterFunc"},
		{"golang.org/x/sync/errgroup", "Group", "Go"},
		{"golang.org/x/sync/errgroup", "Group", "TryGo"},
		{"github.com/loov/schedtest", "Scenario", "Go"},
	} {
		if pkg.Path() != spawner.path {
			continue
		}
		if spawner.recv == "" {
			if pkg.Scope().Lookup(spawner.name) == fn {
				return true
			}
		} else if recv := pkg.Scope().Lookup(spawner.recv); recv != nil {
			if obj, _, _ := types.LookupFieldOrMethod(recv.Type(), true, pkg, spawner.name); obj == fn {
				return true
			}
		}
	}
	return false
}

// funcs finds the unlock calls of one declaration, also those in function
// values.
type funcs struct {
	*Rewriter
	// values holds what the declaration stores in a variable or field.
	values map[token.Pos][]ast.Expr
	bodies map[token.Pos]*ast.BlockStmt // local functions and methods not visited yet
	inside map[token.Pos]bool           // variables that unlockCalls looks into
}

func newFuncs(c *Rewriter, body *ast.BlockStmt) *funcs {
	f := &funcs{c, map[token.Pos][]ast.Expr{}, map[token.Pos]*ast.BlockStmt{}, map[token.Pos]bool{}}
	for _, file := range c.files {
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != body {
				f.bodies[fn.Name.Pos()] = fn.Body
			}
		}
	}
	f.bind(body)
	return f
}

// bind records assignments in body before following calls in it.
func (f *funcs) bind(body *ast.BlockStmt) {
	// assign stores each value in its target, or one call in all of them.
	assign := func(targets, values []ast.Expr) {
		for i, x := range targets {
			if v := f.variable(x); v.IsValid() && len(values) > 0 {
				f.values[v] = append(f.values[v], values[min(i, len(values)-1)])
			}
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			assign(n.Lhs, n.Rhs)
		case *ast.ValueSpec:
			var names []ast.Expr
			for _, name := range n.Names {
				names = append(names, name)
			}
			assign(names, n.Values)
		case *ast.RangeStmt:
			assign([]ast.Expr{n.Key, n.Value}, []ast.Expr{n.X})
		case *ast.CompositeLit:
			t := f.info.TypeOf(n)
			if ptr, ok := t.Underlying().(*types.Pointer); ok {
				t = ptr.Elem()
			}
			if st, ok := t.Underlying().(*types.Struct); ok {
				for i, value := range n.Elts {
					if _, keyed := value.(*ast.KeyValueExpr); !keyed {
						v := st.Field(i).Pos()
						f.values[v] = append(f.values[v], value)
					}
				}
			}
		case *ast.KeyValueExpr:
			assign([]ast.Expr{n.Key}, []ast.Expr{n.Value})
		}
		return true
	})
}

// unlockCalls passes to yield each method that releases a lock and can run
// when n does: one that n calls directly or defers, or one in a function
// value that n calls or passes to a call. A function value that n stores,
// returns or starts on another goroutine does not run.
func (f *funcs) unlockCalls(n ast.Node, yield func(sel *ast.SelectorExpr)) {
	ast.Inspect(n, func(n ast.Node) bool {
		var call *ast.CallExpr
		runs := true
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.RangeStmt:
			f.run(n.X, yield)
		case *ast.GoStmt:
			call, runs = n.Call, false
		case *ast.CallExpr:
			call = n
			fun := f.info.Types[n.Fun]
			runs = !fun.IsType() && !fun.IsBuiltin()
			if fn, ok := typeutil.Callee(f.info, n).(*types.Func); ok && spawns(fn) {
				runs = false
			}
		}
		if call == nil {
			return true
		}
		if runs {
			f.run(call.Fun, yield)
		}
		for _, arg := range call.Args {
			if runs {
				f.run(arg, yield)
			}
			f.unlockCalls(arg, yield)
		}
		// go and defer compute the function right away, too.
		f.unlockCalls(call.Fun, yield)
		return false
	})
}

// run passes to yield the unlock calls that x makes when something calls it,
// or calls a function that it holds.
func (f *funcs) run(x ast.Expr, yield func(sel *ast.SelectorExpr)) {
	switch x := ast.Unparen(x).(type) {
	case *ast.FuncLit:
		f.unlockCalls(x.Body, yield)
		ast.Inspect(x.Body, func(n ast.Node) bool {
			if ret, ok := n.(*ast.ReturnStmt); ok {
				for _, result := range ret.Results {
					f.run(result, yield)
				}
			}
			_, lit := n.(*ast.FuncLit)
			return !lit
		})
	case *ast.CallExpr:
		// The function in the result can come from anywhere in the call.
		if holdsFunc(f.info.TypeOf(x)) {
			for _, part := range append([]ast.Expr{x.Fun}, x.Args...) {
				f.run(part, yield)
			}
		}
	case *ast.CompositeLit:
		for _, elt := range x.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elt = kv.Value
			}
			f.run(elt, yield)
		}
	case *ast.UnaryExpr:
		f.run(x.X, yield)
	case *ast.IndexExpr:
		f.run(x.X, yield)
	case *ast.IndexListExpr:
		f.run(x.X, yield)
	case *ast.SliceExpr:
		f.run(x.X, yield)
	case *ast.TypeAssertExpr:
		f.run(x.X, yield)
	case *ast.SelectorExpr, *ast.Ident, *ast.StarExpr:
		if sel, ok := x.(*ast.SelectorExpr); ok && f.unlocks(sel) {
			yield(sel)
			return
		}
		if v := f.variable(x); !f.inside[v] {
			// Remove the declaration before descending through recursive calls.
			if body := f.bodies[v]; body != nil {
				delete(f.bodies, v)
				f.bind(body)
				f.unlockCalls(body, yield)
			}
			f.inside[v] = true
			for _, value := range f.values[v] {
				f.run(value, yield)
			}
			delete(f.inside, v)
		}
	}
}

// holdsFunc reports whether t is a function, a list of them, or several
// results with one.
func holdsFunc(t types.Type) bool {
	switch t := t.(type) {
	case *types.Tuple:
		for v := range t.Variables() {
			if holdsFunc(v.Type()) {
				return true
			}
		}
		return false
	case nil:
		return false
	}
	// A slice can have itself as its element, even through other slices.
	seen := map[types.Type]bool{}
	for !seen[t] {
		seen[t] = true
		switch u := t.Underlying().(type) {
		case *types.Signature:
			return true
		case *types.Slice:
			t = u.Elem()
		default:
			return false
		}
	}
	return false
}
