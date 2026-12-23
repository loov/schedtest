package contract

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

// spawners lists the functions that call their argument on a goroutine of
// its own, like a go statement.
var spawners = []string{
	"(*sync.WaitGroup).Go",
	"time.AfterFunc",
	"context.AfterFunc",
	"(*golang.org/x/sync/errgroup.Group).Go",
	"(*golang.org/x/sync/errgroup.Group).TryGo",
	"(*github.com/loov/schedtest.Scenario).Go",
}

// funcs finds the unlock calls of one declaration, also those in function
// values.
type funcs struct {
	*Rewriter
	// values holds what the declaration stores in a variable or field.
	values map[token.Pos][]ast.Expr
	inside map[token.Pos]bool // variables that unlockCalls looks into
}

func newFuncs(c *Rewriter, body *ast.BlockStmt) *funcs {
	f := &funcs{c, map[token.Pos][]ast.Expr{}, map[token.Pos]bool{}}
	// assign stores each value in its target, or one call in all of them.
	assign := func(targets, values []ast.Expr) {
		for i, x := range targets {
			if v := c.variable(x); v.IsValid() && len(values) > 0 {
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
		case *ast.KeyValueExpr:
			assign([]ast.Expr{n.Key}, []ast.Expr{n.Value})
		}
		return true
	})
	return f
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
		case *ast.DeferStmt:
			call = n.Call
		case *ast.CallExpr:
			call = n
			fun := f.info.Types[n.Fun]
			runs = !fun.IsType() && !fun.IsBuiltin()
			if sel, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr); ok && runs {
				fn, ok := f.info.Uses[sel.Sel].(*types.Func)
				runs = !ok || !slices.Contains(spawners, fn.FullName())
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
	case *ast.SliceExpr:
		f.run(x.X, yield)
	case *ast.TypeAssertExpr:
		f.run(x.X, yield)
	case *ast.SelectorExpr, *ast.Ident, *ast.IndexExpr, *ast.StarExpr:
		if sel, ok := x.(*ast.SelectorExpr); ok && f.unlocks(sel) {
			yield(sel)
			return
		}
		if v := f.variable(x); !f.inside[v] {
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
