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
		{"github.com/loov/schedtest", "Scenario", "Group"},
		{"github.com/loov/schedtest", "Run", "Go"},
		{"github.com/loov/schedtest", "Run", "AfterFunc"},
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
	unknown  ast.Expr           // first unresolved function variable
	body     *ast.BlockStmt     // the declaration we started from
	visited  map[token.Pos]bool // declarations already checked for calls
	followed map[callback]bool
}

// Calling a function and calling its return value follow different paths.
type callback struct {
	pos    token.Pos
	result bool
}

func newFuncs(c *Rewriter, body *ast.BlockStmt) *funcs {
	f := &funcs{
		Rewriter: c,
		body:     body,
		visited:  map[token.Pos]bool{},
		followed: map[callback]bool{},
	}
	if c.decls == nil {
		c.decls = map[token.Pos]*ast.FuncDecl{}
		c.values = map[token.Pos][]ast.Expr{}
		for _, file := range c.files {
			f.bind(file)
			for _, decl := range file.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok {
					c.decls[fn.Name.Pos()] = fn
				}
			}
		}
	}
	return f
}

// bind records callbacks even when a caller or constructor in another
// file supplies them.
func (f *funcs) bind(file *ast.File) {
	// assign stores each value in its target, or one call in all of them.
	assign := func(targets, values []ast.Expr) {
		for i, x := range targets {
			if v := f.variable(x); v.IsValid() && len(values) > 0 {
				f.values[v] = append(f.values[v], values[min(i, len(values)-1)])
			}
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			// A method expression includes its receiver as the first parameter.
			sig, ok := f.info.TypeOf(n.Fun).(*types.Signature)
			if !ok || sig.Params().Len() == 0 {
				break
			}
			for i, arg := range n.Args {
				p := sig.Params().At(min(i, sig.Params().Len()-1))
				if p.Pkg() == f.pkg && holdsFunc(p.Type()) {
					f.values[p.Pos()] = append(f.values[p.Pos()], arg)
				}
			}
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
	f.follow(x, false, yield)
}

// follow also checks the returned functions when the caller uses the
// result as a function. Merely storing an unlock must leave the lock held.
func (f *funcs) follow(x ast.Expr, result bool, yield func(sel *ast.SelectorExpr)) {
	switch x := ast.Unparen(x).(type) {
	case *ast.FuncLit:
		f.unlockCalls(x.Body, yield)
		if result {
			f.results(x.Type, x.Body, yield)
		}
	case *ast.CallExpr:
		// The function in the result can come from anywhere in the call.
		if holdsFunc(f.info.TypeOf(x)) {
			f.follow(x.Fun, true, yield)
			for _, part := range x.Args {
				f.run(part, yield)
			}
		}
	case *ast.CompositeLit:
		for _, elt := range x.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elt = kv.Value
			}
			f.follow(elt, result, yield)
		}
	case *ast.UnaryExpr:
		f.follow(x.X, result, yield)
	case *ast.IndexExpr:
		f.follow(x.X, result, yield)
	case *ast.IndexListExpr:
		f.follow(x.X, result, yield)
	case *ast.SliceExpr:
		f.follow(x.X, result, yield)
	case *ast.TypeAssertExpr:
		f.follow(x.X, result, yield)
	case *ast.StarExpr:
		f.follow(x.X, result, yield)
	case *ast.SelectorExpr, *ast.Ident:
		if sel, ok := x.(*ast.SelectorExpr); ok && f.unlocks(sel) {
			yield(sel)
			return
		}
		v := f.variable(x)
		key := callback{v, result}
		if !f.followed[key] {
			f.followed[key] = true
			if sel, ok := x.(*ast.SelectorExpr); ok {
				if s := f.info.Selections[sel]; s != nil && s.Kind() != types.FieldVal && types.IsInterface(s.Recv()) {
					f.dispatch(s.Obj().(*types.Func), result, yield)
				}
			}
			if fn := f.decls[v]; fn != nil && fn.Body != nil && fn.Body != f.body {
				if !f.visited[v] {
					f.visited[v] = true
					f.unlockCalls(fn.Body, yield)
				}
				if result {
					f.results(fn.Type, fn.Body, yield)
				}
			}
			if len(f.values[v]) == 0 && f.unknown == nil {
				id, _ := x.(*ast.Ident)
				if sel, ok := x.(*ast.SelectorExpr); ok {
					id = sel.Sel
				}
				if variable, ok := f.info.Uses[id].(*types.Var); ok {
					switch variable.Type().Underlying().(type) {
					case *types.Signature, *types.Pointer:
						if holdsFunc(variable.Type()) {
							f.unknown = x
						}
					}
				}
			}
			for _, value := range f.values[v] {
				f.follow(value, result, yield)
			}
		}
	}
}

// dispatch checks each local method that can supply this interface method.
// Compare signatures rather than the whole interface since a promoted
// method can come from a receiver that lacks the other methods.
func (f *funcs) dispatch(want *types.Func, result bool, yield func(*ast.SelectorExpr)) {
	for _, file := range f.files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || fn.Name.Name != want.Name() {
				continue
			}
			recv := f.info.TypeOf(fn.Recv.List[0].Type)
			obj, _, _ := types.LookupFieldOrMethod(recv, true, f.pkg, want.Name())
			method, ok := obj.(*types.Func)
			if !ok || method.Id() != want.Id() {
				continue
			}
			// Instantiating a receiver can change its parameter and
			// result types. It cannot change their counts or variadic form.
			if have, need := method.Origin().Signature(), want.Signature(); !types.Identical(have, need) {
				if have.RecvTypeParams().Len() == 0 || have.Params().Len() != need.Params().Len() ||
					have.Results().Len() != need.Results().Len() || have.Variadic() != need.Variadic() {
					continue
				}
			}
			f.follow(fn.Name, result, yield)
		}
	}
}

// results follows explicit returns and named results of bare returns.
func (f *funcs) results(typ *ast.FuncType, body *ast.BlockStmt, yield func(sel *ast.SelectorExpr)) {
	ast.Inspect(body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			for _, x := range n.Results {
				f.run(x, yield)
			}
			if len(n.Results) == 0 && typ.Results != nil {
				for _, field := range typ.Results.List {
					for _, id := range field.Names {
						f.run(id, yield)
					}
				}
			}
		}
		return true
	})
}

// holdsFunc reports whether a caller could obtain a callback from a result
// directly, by dereferencing, indexing or asserting its type.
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
		case *types.Signature, *types.Interface:
			return true
		case *types.Pointer:
			t = u.Elem()
		case *types.Array:
			t = u.Elem()
		case *types.Map:
			t = u.Elem()
		case *types.Slice:
			t = u.Elem()
		default:
			return false
		}
	}
	return false
}
