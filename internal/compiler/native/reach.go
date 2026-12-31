package native

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/cfg"
)

// nativeReach finds the functions of the package that synchronize, by
// themselves or through another one. A direct call of such a method gets a
// step. The search follows every mention of a function rather than calls
// only, so it needs no flow analysis. It does not see the source of other
// packages or calls that they make through reflection.
type nativeReach struct {
	*source
	prefix      string
	foreignVars map[*types.Var]bool
	syncMethods map[string][]*types.Func // possible interface targets by method ID
	declared    []*types.Func            // methods of the package in source order
	values      []functionValue          // functions that a variable can hold
}

// syncOp describes what an operation can do to other goroutines.
type syncOp int

const (
	noSync     syncOp = 0
	releases   syncOp = 1 << iota // only unlocks
	syncs                         // blocks, wakes others or accesses shared data atomically
	locks                         // may enter a critical section
	callsActor                    // calls an actor callback, possibly using the original gate
	anySync    = releases | syncs | locks
)

// reached describes the function with an operation that a search found.
// The zero value means that it found none.
type reached struct{ name string }

// functionValue is a function literal or the name of a function outside of
// a call.
type functionValue struct {
	node ast.Expr
	sig  *types.Signature
}

// nativeReach collects the native methods and function values of the
// package.
func (s *source) nativeReach() *nativeReach {
	// One prefix for the whole package keeps wrapper names clear of every
	// identifier in the package.
	prefix := "_sched"
	// Implicit import names appear in Uses but not Defs.
	for _, names := range []map[*ast.Ident]types.Object{s.info.Defs, s.info.Uses} {
		for id := range names {
			for strings.HasPrefix(id.Name, prefix) {
				prefix += "_"
			}
		}
	}
	r := &nativeReach{source: s, prefix: prefix, foreignVars: make(map[*types.Var]bool)}
	// A local interface can dispatch to a standard synchronizer even if
	// the package has no matching concrete method of its own.
	r.syncMethods = make(map[string][]*types.Func)
	for _, path := range []string{"sync", "sync/atomic"} {
		pkg, err := s.importer.Import(path)
		if err != nil {
			s.fail(s.files[0], err.Error())
		}
		for _, name := range pkg.Scope().Names() {
			obj, ok := pkg.Scope().Lookup(name).(*types.TypeName)
			if !ok || !obj.Exported() {
				continue
			}
			if t, ok := obj.Type().(*types.Named); ok {
				for m := range t.Methods() {
					if m.Exported() {
						r.syncMethods[m.Id()] = append(r.syncMethods[m.Id()], m)
					}
				}
			}
		}
	}
	r.declared = s.methods()
	var wrapped []functionValue // after the others, which name the code that runs
	for _, file := range s.files {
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
			if parent, ok := stack[at].(*ast.CallExpr); ok {
				if fn, ok := s.info.Uses[id].(*types.Func); ok && parent.Fun == value && fn.Pkg() != nil && fn.Pkg().Path() == "sync" {
					// The function that sync.OnceFunc returns blocks.
					if v.sig, ok = s.info.TypeOf(parent).(*types.Signature); ok {
						wrapped = append(wrapped, v)
					}
					return true
				}
				if parent.Fun == value || s.cleanup(parent) {
					return true
				}
			}
			r.values = append(r.values, v)
			return true
		})
	}
	r.values = append(r.values, wrapped...)
	return r
}

// cleanup recognizes testing's own cleanup method. An arbitrary foreign
// call can store a callback for retrieval even when it returns nothing.
func (s *source) cleanup(call *ast.CallExpr) bool {
	fn, ok := callee(s.info, call.Fun)
	if !ok || fn.Pkg() == nil || fn.Pkg().Path() != "testing" {
		return false
	}
	t := fn.Pkg().Scope().Lookup("T")
	cleanup, _, _ := types.LookupFieldOrMethod(t.Type(), true, fn.Pkg(), "Cleanup")
	return fn == cleanup
}

// operation returns what n does itself, leaving out its children and calls
// of functions with source.
func (s *nativeReach) operation(n ast.Node) syncOp {
	channel := func(x ast.Expr) bool {
		t := s.info.TypeOf(x)
		if t == nil {
			return false
		}
		return gosource.SomeTerm(t, func(t types.Type) bool {
			_, ok := t.(*types.Chan)
			return ok
		})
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
		if recv := fn.Signature().Recv(); recv != nil && types.IsInterface(recv.Type()) {
			for _, m := range s.syncMethods[fn.Id()] {
				if gosource.MayMatchMethod(m.Signature(), fn.Signature()) {
					fn = m
					break
				}
			}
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
	started, jumped := false, false
	var lock *ast.CallExpr
	start := func(call *ast.CallExpr, stack []ast.Node) {
		started = true
		if !jumped && r.acquires(call, stack) {
			lock = call
		}
	}
	helpers := make(map[ast.Node]reached)
	unlocks := make(map[ast.Node]bool)
	var bad, firstHelper reached
	var helperPos token.Pos
	r.each(decl.Body, func(n ast.Node, stack []ast.Node) {
		if bad.name != "" {
			return
		}
		if launch, ok := n.(*ast.GoStmt); ok {
			r.checkLaunch(launch, false)
		}
		if branch, ok := n.(*ast.BranchStmt); ok && branch.Tok == token.GOTO {
			jumped = true
			// A backward jump can repeat the first call even when it
			// appears only once and outside any loop.
			if label := r.info.Uses[branch.Label]; helperPos.IsValid() && (label == nil || label.Pos() < helperPos) {
				bad = firstHelper
			}
			return
		}
		id, _ := n.(*ast.Ident)
		call := called(id, stack)
		op := r.operation(n)
		// Preorder visits a helper's name before its arguments. The
		// lock only covers calls that follow the entire expression.
		holds := lock != nil && n.Pos() >= lock.End()
		release := (holds || !started) && !deferred(call, stack) &&
			(op == releases || r.from(n, releases, map[ast.Node]bool{}).name != "")
		if holds && release {
			unlocks[n] = true
		}
		// Matching a sync method does not rule out a local
		// implementation of the same interface that also takes a lock.
		inner := r.from(n, syncs|locks, map[ast.Node]bool{})
		if inner.name == "" {
			if op == locks || op == syncs {
				if !started {
					start(call, stack)
				}
				return
			}
			// A release can be the first operation, including in
			// a helper that does nothing else.
			if release {
				started = true
			}
			return
		}
		if started {
			// A helper saved for later can run after the unlock.
			for _, outer := range stack {
				switch outer.(type) {
				case *ast.DeferStmt, *ast.GoStmt, *ast.FuncLit:
					bad = inner
					return
				}
			}
			if !holds || r.from(n, locks, map[ast.Node]bool{}).name != "" {
				bad = inner
				return
			}
			if call != nil {
				n = call // arguments execute before the helper
			}
			helpers[n] = inner
			return
		}
		start(call, stack)
		callee, _ := r.info.Uses[id].(*types.Func)
		// Even the first helper in source order can run last.
		once := callee != nil && r.functions[callee.Origin()] != nil && call != nil && !deferred(call, stack)
		for _, outer := range stack {
			switch outer.(type) {
			case *ast.ForStmt, *ast.RangeStmt, *ast.FuncLit, *ast.GoStmt:
				once = false
			}
		}
		if !once || r.afterCaseTest(stack) {
			bad = inner
		} else {
			// Arguments execute before the helper. Any synchronization
			// there takes the step that would cover the helper.
			for _, arg := range call.Args {
				if _, lit := ast.Unparen(arg).(*ast.FuncLit); lit {
					continue // covered follows calls of the callback in the helper
				}
				if r.search(arg, inner.name, anySync, map[ast.Node]bool{}).name != "" {
					bad = inner
					return
				}
			}
			firstHelper, helperPos = inner, call.Pos()
			bad = r.covered(callee.Origin(), active)
		}
	})
	if bad.name == "" && len(helpers) > 0 && len(unlocks) > 0 {
		return unlockedHelper(decl.Body, helpers, unlocks)
	}
	return bad
}

// afterCaseTest reports whether a helper in a default clause runs
// after synchronization in a later case test. The tests execute before
// default regardless of where it appears in the source.
func (r *nativeReach) afterCaseTest(stack []ast.Node) bool {
	for i, n := range stack {
		clause, ok := n.(*ast.CaseClause)
		if !ok || clause.List != nil {
			continue
		}
		sw, ok := stack[i-2].(*ast.SwitchStmt)
		if !ok {
			continue // type switch
		}
		for _, stmt := range sw.Body.List {
			if stmt.Pos() <= clause.Pos() {
				continue
			}
			for _, test := range stmt.(*ast.CaseClause).List {
				if r.search(test, "case", anySync, map[ast.Node]bool{}).name != "" {
					return true
				}
			}
		}
	}
	return false
}

// unlockedHelper checks every path from a release to a helper, including
// back edges that run the same helper again without the lock.
func unlockedHelper(body *ast.BlockStmt, helpers map[ast.Node]reached, unlocks map[ast.Node]bool) reached {
	flow := cfg.New(body, func(*ast.CallExpr) bool { return true })
	// cfg puts the whole receive assignment before the choice and
	// only the first target in the chosen case. Evaluate the channel
	// before the choice, then both targets if the case runs.
	receives := make(map[ast.Node]ast.Expr)
	for _, b := range flow.Blocks {
		if b.Kind != cfg.KindSelectCaseBody {
			continue
		}
		clause := b.Stmt.(*ast.CommClause)
		if assign, ok := clause.Comm.(*ast.AssignStmt); ok {
			receives[assign] = assign.Rhs[0]
			if len(assign.Lhs) == 2 {
				b.Nodes = slices.Insert(b.Nodes, 1, ast.Node(assign.Lhs[1]))
			}
		}
	}
	seen := make(map[*cfg.Block]bool)
	var walk func(*cfg.Block, bool) reached
	walk = func(b *cfg.Block, released bool) reached {
		if was, ok := seen[b]; ok && (was || !released) {
			return reached{}
		}
		seen[b] = released
		nodes := b.Nodes
		// cfg puts range targets before the loop. Go reevaluates
		// an assignment target on each iteration.
		if loop, ok := b.Stmt.(*ast.RangeStmt); ok && b.Kind == cfg.KindRangeBody && loop.Tok == token.ASSIGN {
			targets := []ast.Node{loop.Key}
			if loop.Value != nil {
				targets = append(targets, loop.Value)
			}
			nodes = append(targets, nodes...)
		}
		for _, stmt := range nodes {
			if recv := receives[stmt]; recv != nil {
				stmt = recv
			}
			// A release in an argument precedes the enclosing call
			// even though a preorder walk visits that call first.
			var end token.Pos
			var pending reached
			for n := range ast.Preorder(stmt) {
				if helper := helpers[n]; helper.name != "" {
					if released {
						return helper
					}
					if n.End() > end {
						pending, end = helper, n.End()
					}
				}
				if unlocks[n] {
					if n.Pos() < end {
						return pending
					}
					released = true
				}
			}
		}
		for _, next := range b.Succs {
			if found := walk(next, released); found.name != "" {
				return found
			}
		}
		return reached{}
	}
	return walk(flow.Blocks[0], false)
}

// acquires recognizes a top-level lock call or a chain of helpers
// consisting entirely of that call. A conditional call, a TryLock or
// a helper that also unlocks cannot establish a held lock on return.
func (r *nativeReach) acquires(call *ast.CallExpr, stack []ast.Node) bool {
	if call == nil || len(stack) < 2 {
		return false
	}
	stmt, ok := stack[1].(*ast.ExprStmt)
	if !ok || ast.Unparen(stmt.X) != call {
		return false
	}
	seen := map[*types.Func]bool{}
	for {
		fn, ok := callee(r.info, call.Fun)
		if !ok || seen[fn] {
			return false
		}
		seen[fn] = true
		if fn.Pkg() != nil && fn.Pkg().Path() == "sync" {
			recv := fn.Signature().Recv()
			return recv != nil && !types.IsInterface(recv.Type()) && (fn.Name() == "Lock" || fn.Name() == "RLock")
		}
		decl := r.functions[fn.Origin()]
		if decl == nil || decl.Body == nil || len(decl.Body.List) != 1 {
			return false
		}
		stmt, ok = decl.Body.List[0].(*ast.ExprStmt)
		if !ok {
			return false
		}
		call, ok = ast.Unparen(stmt.X).(*ast.CallExpr)
		if !ok {
			return false
		}
	}
}

// deferred reports whether call runs on return from the enclosing method.
// Arguments to defer run immediately and a defer inside a closure runs
// when the closure returns.
func deferred(call *ast.CallExpr, stack []ast.Node) bool {
	if call == nil {
		return false
	}
	for _, n := range stack {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.DeferStmt:
			lit, ok := ast.Unparen(n.Call.Fun).(*ast.FuncLit)
			return n.Call == call || ok && lit.Pos() <= call.Pos() && call.End() <= lit.End()
		}
	}
	return false
}

// called returns the call whose function id names, or nil.
func called(id *ast.Ident, stack []ast.Node) *ast.CallExpr {
	if id == nil {
		return nil
	}
	x := ast.Expr(id)
	for i := len(stack) - 1; i >= 0; i-- {
		switch outer := stack[i].(type) {
		case *ast.SelectorExpr, *ast.ParenExpr, *ast.IndexExpr, *ast.IndexListExpr:
			x = outer.(ast.Expr)
		case *ast.CallExpr:
			if outer.Fun == x {
				return outer
			}
			return nil
		default:
			return nil
		}
	}
	return nil
}

// each calls visit for the nodes under root with their ancestors, leaving
// out actors that the overlay checks on their own.
func (r *nativeReach) each(root ast.Node, visit func(n ast.Node, stack []ast.Node)) {
	ast.PreorderStack(root, nil, func(n ast.Node, stack []ast.Node) bool {
		if lit, ok := n.(*ast.FuncLit); ok && r.actorParam(lit) != nil && r.gates[r.fs.File(lit.Pos())] {
			return false
		}
		visit(n, stack)
		return true
	})
}

// checkLaunch applies to go statements in the actor and in any
// helper that can run on its behalf, including unmarked siblings.
func (r *nativeReach) checkLaunch(n *ast.GoStmt, actor bool) {
	// Even an actor literal cannot share its actor's gate with
	// the goroutine that starts it.
	if r.actorFunc(n.Call.Fun) || slices.ContainsFunc(n.Call.Args, r.actorFunc) || actor && r.nativeMethod(n.Call) != nil {
		r.fail(n, "native calls in go statements run on another goroutine; call the method from an actor")
	}
	// Also follow helpers that supply an actor callback indirectly.
	// The callback itself has wrappers, so a search for unwrapped
	// synchronization alone would skip it.
	if r.search(n.Call.Fun, "go", callsActor, map[ast.Node]bool{}).name != "" {
		r.fail(n, "actor calls in nested function literals or helpers can share a gate with another goroutine")
	}
}

// search finds an operation matching mask that the code in
// root may run. name is the function that holds the code.
func (r *nativeReach) search(root ast.Node, name string, mask syncOp, seen map[ast.Node]bool) (found reached) {
	if seen[root] {
		return found
	}
	seen[root] = true
	r.each(root, func(n ast.Node, _ []ast.Node) {
		if found.name != "" {
			return
		}
		if launch, ok := n.(*ast.GoStmt); ok && mask&callsActor == 0 {
			r.checkLaunch(launch, false)
		}
		if call, ok := n.(*ast.CallExpr); ok && mask&callsActor != 0 && r.actorFunc(call.Fun) {
			found.name = name
			return
		}
		if r.operation(n)&mask != 0 {
			found.name = name
			return
		}
		found = r.from(n, mask, seen)
	})
	return found
}

// from is search for the functions that n itself may run, leaving out its
// children.
func (r *nativeReach) from(n ast.Node, mask syncOp, seen map[ast.Node]bool) (found reached) {
	switch n := n.(type) {
	case *ast.Ident:
		switch obj := r.info.Uses[n].(type) {
		case *types.Func:
			return r.function(obj.Origin(), mask, seen)
		case *types.Var:
			return r.held(obj.Type(), obj, mask, seen)
		}
		return found
	case *ast.CallExpr:
		// Code outside this package can call the methods of an
		// argument, including through a saved function value. A local
		// declaration or literal has a body we can inspect directly.
		fn, direct := callee(r.info, n.Fun)
		_, literal := ast.Unparen(n.Fun).(*ast.FuncLit)
		if !literal && (!direct || fn.Pkg() != r.pkg) && r.info.Types[n.Fun].IsValue() {
			gosource.SomeTerm(r.info.TypeOf(n.Fun), func(t types.Type) bool {
				sig, ok := t.(*types.Signature)
				if !ok {
					return false
				}
				for i := range sig.Params().Len() {
					t := sig.Params().At(i).Type().Underlying()
					if sig.Variadic() && i == sig.Params().Len()-1 {
						// One expression can supply the entire argument list.
						args := len(n.Args)
						if args == 1 {
							if tuple, ok := r.info.TypeOf(n.Args[0]).(*types.Tuple); ok {
								args = tuple.Len()
							}
						}
						if args <= i {
							break
						}
						t = t.(*types.Slice).Elem().Underlying()
					}
					if iface, ok := t.(*types.Interface); ok {
						for m := range iface.Methods() {
							if found = r.function(m, mask, seen); found.name != "" {
								return true
							}
						}
					}
				}
				return false
			})
			if found.name != "" {
				return found
			}
			targets := r.foreignTargets(n, fn)
			for _, m := range targets.methods {
				if found = r.function(m, mask, seen); found.name != "" {
					return found
				}
			}
			if targets.opaque {
				return r.callback(nil, mask, seen)
			}
			for _, t := range targets.callbacks {
				if found = r.held(t, nil, mask, seen); found.name != "" {
					return found
				}
			}
		}
	case *ast.IndexExpr:
		if _, ok := callee(r.info, n.X); ok {
			return found // type arguments of a generic function
		}
	case *ast.TypeAssertExpr, *ast.UnaryExpr, *ast.StarExpr:
	default:
		return found
	}
	if x := n.(ast.Expr); r.info.Types[x].IsValue() {
		return r.held(r.info.TypeOf(x), nil, mask, seen)
	}
	return found
}

// Without a direct callee the call can run any function of another
// package that the source mentions as a value.
func (r *nativeReach) foreignTargets(call *ast.CallExpr, direct *types.Func) (found foreignTargets) {
	if direct != nil {
		r.foreignCalls(call, direct, calleeName(r.info, call.Fun), &found)
		return found
	}
	// A function returned by an imported helper need not have a
	// name here. It can still invoke callbacks in the arguments.
	for _, t := range r.argumentTypes(call) {
		for _, arg := range elementArgs(t, map[types.Type]bool{}) {
			if arg.iface == nil {
				found.callbacks = append(found.callbacks, arg.typ)
			} else {
				found.opaque = true
			}
		}
	}
	gosource.SomeTerm(r.info.TypeOf(call.Fun), func(t types.Type) bool {
		sig, ok := t.(*types.Signature)
		if !ok {
			return false
		}
		for _, value := range r.values {
			id, _ := value.node.(*ast.Ident)
			if fn, ok := r.info.Uses[id].(*types.Func); ok && sameArity(value.sig, sig) {
				r.foreignCalls(call, fn, id, &found)
			}
		}
		return false
	})
	return found
}

// function is search for a call of fn. A call through an interface can
// select every method of that name.
func (r *nativeReach) function(fn *types.Func, mask syncOp, seen map[ast.Node]bool) (found reached) {
	if recv := fn.Signature().Recv(); recv != nil && types.IsInterface(recv.Type()) {
		for _, m := range r.declared {
			if m.Id() == fn.Id() && gosource.MayMatchMethod(m.Signature(), fn.Signature()) {
				if found = r.function(m, mask, seen); found.name != "" {
					return found
				}
			}
		}
		return found
	}
	if decl := r.functions[fn]; decl != nil && decl.Body != nil {
		return r.search(decl.Body, r.nativeName(fn), mask, seen)
	}
	return found
}

// held is search for a function of type t that a variable or an expression
// supplies.
func (r *nativeReach) held(t types.Type, v *types.Var, mask syncOp, seen map[ast.Node]bool) (found reached) {
	gosource.SomeTerm(t, func(t types.Type) bool {
		sig, ok := t.(*types.Signature)
		if !ok || v != nil && r.foreign(v) {
			return false
		}
		found = r.callback(sig, mask, seen)
		return found.name != ""
	})
	return found
}

// A nil signature means the storage type is unknown.
func (r *nativeReach) callback(sig *types.Signature, mask syncOp, seen map[ast.Node]bool) (found reached) {
	for _, value := range r.values {
		if sig != nil && (!sameArity(value.sig, sig) || takesActor(sig) && !takesActor(value.sig)) {
			continue
		}
		if found = r.search(value.node, "the function at "+r.position(value.node), mask, seen); found.name != "" {
			return found
		}
	}
	return found
}

// foreign reports whether v only holds a function made by another package.
func (r *nativeReach) foreign(v *types.Var) bool {
	if v.IsField() || v.Parent() == r.pkg.Scope() {
		return false
	}
	if foreign, ok := r.foreignVars[v]; ok {
		return foreign
	}
	// A later assignment says nothing about the initial value of a
	// parameter or an implicit type-switch variable. Require a local
	// declaration and check every write, including its initializer.
	declared, assigned, valid := false, false, true
	r.inspect(func(n ast.Node, stack []ast.Node) {
		id, ok := n.(*ast.Ident)
		if !valid || !ok || r.info.ObjectOf(id) != v {
			return
		}
		how, outer := useOf(id, stack)
		if r.info.Defs[id] == v {
			declared = true
		} else if how == read {
			return
		}
		var rhs []ast.Expr
		switch parent := outer[len(outer)-1].(type) {
		case *ast.AssignStmt:
			rhs = parent.Rhs
		case *ast.ValueSpec:
			rhs = parent.Values
			if len(rhs) == 0 {
				return
			}
		default:
			valid = false
			return
		}
		call, ok := ast.Unparen(rhs[0]).(*ast.CallExpr)
		if len(rhs) != 1 || !ok {
			valid = false
			return
		}
		fn, _ := callee(r.info, call.Fun)
		assigned = true
		valid = gosource.CancelConstructor(fn)
	})
	foreign := declared && assigned && valid
	r.foreignVars[v] = foreign
	return foreign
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
