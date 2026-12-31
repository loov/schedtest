package contract

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"github.com/loov/schedtest/internal/gosource"
	"golang.org/x/tools/go/types/typeutil"
)

// spawners run their argument on another goroutine.
var spawners = []struct{ path, recv, name string }{
	{"sync", "WaitGroup", "Go"},
	{"time", "", "AfterFunc"},
	{"context", "", "AfterFunc"},
	{"golang.org/x/sync/errgroup", "Group", "Go"},
	{"golang.org/x/sync/errgroup", "Group", "TryGo"},
	{"github.com/loov/schedtest", "Scenario", "Go"},
	{"github.com/loov/schedtest", "Scenario", "Group"},
	{"github.com/loov/schedtest", "Scheduler", "Go"},
	{"github.com/loov/schedtest", "Scheduler", "AfterFunc"},
}

// spawns reports whether fn runs its argument on another goroutine.
func spawns(fn *types.Func) bool {
	if fn == nil || fn.Pkg() == nil {
		return false
	}
	pkg := fn.Pkg()
	for _, spawner := range spawners {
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
	unknown   ast.Expr           // first unresolved function variable
	body      *ast.BlockStmt     // the declaration we started from
	visited   map[token.Pos]bool // declarations already checked for calls
	followed  map[callback][][]int
	pending   map[*ast.CallExpr]int
	launchers map[token.Pos]bool
}

// Calling a function and calling its return value follow different paths.
type callback struct {
	pos    token.Pos
	method *types.Func // interface instantiations share a position, but can dispatch differently
}

func newFuncs(c *Rewriter, body *ast.BlockStmt) *funcs {
	return bindFuncs(c, body, nil)
}

// A contract expression has a separate syntax tree and type information.
// Resolve its local assignments with the same rules as package code.
func bindFuncs(c *Rewriter, body *ast.BlockStmt, expr ast.Expr) *funcs {
	f := &funcs{
		Rewriter: c,
		body:     body,
		visited:  map[token.Pos]bool{},
		followed: map[callback][][]int{},
		pending:  map[*ast.CallExpr]int{},
	}
	if c.decls == nil {
		c.views = fieldViews{fieldGroups{}, fieldGroups{}}.with(c.info)
		c.decls = map[token.Pos]*ast.FuncDecl{}
		c.values = map[token.Pos][]binding{}
		c.addressed = map[token.Pos]bool{}
		var pending bindings
		if expr != nil {
			f.bind(expr, &pending)
		}
		for _, file := range c.files {
			f.bind(file, &pending)
			for _, decl := range file.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok {
					c.decls[fn.Name.Pos()] = fn
				}
			}
		}
		// T{...} names the fields of the constraint. Connect them to
		// the fields used by callers of each instantiation.
		for id, inst := range c.info.Instances {
			fn, ok := c.info.Uses[id].(*types.Func)
			if !ok || fn.Pkg() != c.pkg {
				continue
			}
			for i := range inst.TypeArgs.Len() {
				param := fn.Signature().TypeParams().At(i)
				if st := pending.literals[param]; st != nil {
					if actual, ok := literalShape(inst.TypeArgs.At(i)).(*types.Struct); ok {
						c.views.shared.linkStruct(st, actual)
					}
				}
			}
		}
		// All parameter bindings and assignments must be available before
		// following references, including those in other files or loops.
		c.elements = map[token.Pos][]element{}
		c.targets = map[ast.Expr]*callTargets{}
		for changed := true; changed && !c.exhausted(); {
			changed, c.grown = false, false
			c.round++
			for _, a := range pending.assertions {
				c.dynamicTypes(single(a.x), func(b binding) {
					t := c.bindingType(b)
					for _, to := range a.to {
						if types.Identical(to, t) {
							c.views.copied(to, t)
						}
					}
				})
			}
			for _, target := range pending.calls {
				call := target.call
				fun := binding{x: call.Fun, index: target.index}
				c.sourceValues(fun, true, func(target ast.Expr, _ int) {
					if yield := pending.yields[target]; yield != nil {
						for i, value := range c.assigned(call.Args) {
							if yield(i, value) {
								changed = true
							}
						}
					} else if seq, ok := target.(*ast.CallExpr); ok {
						if c.bindIterator(seq, func(i int, b binding) bool {
							return c.bindCallback(single(call.Args[0]), i, b, &pending)
						}) {
							changed = true
						}
					} else if op := c.collectionTarget(target); op.transfers() {
						if c.transfer(call, op, &pending) {
							changed = true
						}
					} else if op.callback() {
						if c.bindCollectionCallback(call, op, &pending) {
							changed = true
						}
					} else if c.bindArgs(target, c.assigned(call.Args), call.Ellipsis.IsValid()) {
						changed = true
					}
				})
			}
			// Even a no-op copy links element types. Decide which
			// elements it can write only after binding the headers.
			for _, call := range pending.builtins {
				values := c.sliceValues(call)
				if c.sliceStore(call) {
					for _, value := range values {
						if c.bindStore(store{&ast.IndexExpr{X: call.Args[0]}, value, false}) {
							changed = true
						}
					}
				}
			}
			for _, s := range pending.stores {
				if c.bindStore(s) {
					changed = true
				}
			}
			changed = changed || c.grown
		}
	}
	return f
}

// An assertion or type switch copies the concrete value out of an
// interface. Two identical types can only declare their fields apart
// where they spell out a struct.
type assertion struct {
	x  ast.Expr
	to []types.Type
}

func structLiteral(t types.Type) bool {
	switch u := types.Unalias(t).(type) {
	case *types.Struct:
		return true
	case *types.Map:
		return structLiteral(u.Key()) || structLiteral(u.Elem())
	case elementType:
		return structLiteral(u.Elem())
	}
	return false
}

// A store can supply a function to an indirect call. That call
// can in turn supply the destination of another store.
type bindings struct {
	literals   map[*types.TypeParam]*types.Struct
	assertions []assertion
	stores     []store
	builtins   []*ast.CallExpr
	calls      []pendingCall
	yields     map[ast.Expr]yieldBinding
	sequences  map[*ast.CallExpr]bool
}

type pendingCall struct {
	call  *ast.CallExpr
	index int // result supplying the callee, e.g. the sequence in AppendSeq(pair())
}

type yieldBinding func(index int, value binding) bool

// Bind a call of the implicit yield argument, whether the consumer is
// a range loop or a library function collecting the sequence.
func (p *bindings) iterate(seq binding, bind yieldBinding) {
	yield := &ast.FuncLit{Body: &ast.BlockStmt{}}
	if p.yields == nil {
		p.yields = make(map[ast.Expr]yieldBinding)
	}
	p.yields[yield] = bind
	call := &ast.CallExpr{Fun: seq.x, Args: []ast.Expr{yield}}
	p.calls = append(p.calls, pendingCall{call, seq.index})
}

// A call can supply several arguments, assignments or return values.
// Keep the result index with the expression until we reach its body.
type binding struct {
	x       ast.Expr
	index   int
	element types.Type // type of an implicit selection, e.g. a range variable
	mapKey  bool       // range selects a key instead of an element
	packed  bool       // argument packed into a fresh variadic slice
	initial bool       // assigned by the declaration itself
}

// maxWork bounds the values followed for one package, which take about
// a second. Of the standard library only go/types needs more, and the
// other packages stay below a tenth of it.
const maxWork = 5_000_000

// spent counts one followed value and reports whether the limit is
// reached. The analysis then stops with an incomplete answer and
// unguarded refuses every ensures that depends on it.
func (c *Rewriter) spent(keys selections) bool {
	if len(keys) > maxSelections {
		c.deep = true
	}
	c.work++
	return c.exhausted()
}

func (c *Rewriter) exhausted() bool { return c.deep || c.work > maxWork }

func single(x ast.Expr) binding { return binding{x: x} }

func (c *Rewriter) assigned(values []ast.Expr) []binding {
	if len(values) == 1 {
		if t, ok := c.info.TypeOf(values[0]).(*types.Tuple); ok {
			out := make([]binding, t.Len())
			for i := range out {
				out[i] = binding{x: values[0], index: i}
			}
			return out
		}
	}
	out := make([]binding, len(values))
	for i, x := range values {
		out[i] = single(x)
	}
	return out
}

func (c *Rewriter) bindingType(b binding) types.Type {
	if b.element != nil {
		return b.element
	}
	t := c.info.TypeOf(b.x)
	if tuple, ok := t.(*types.Tuple); ok {
		return tuple.At(b.index).Type()
	}
	return t
}

// Bind to the parameters of the actual function. A variable declared
// with an explicit function type has unrelated parameter positions.
func (c *Rewriter) bindArgs(target ast.Expr, args []binding, spread bool) bool {
	if sel, ok := ast.Unparen(target).(*ast.SelectorExpr); ok && c.unlocks(sel) &&
		c.info.Selections[sel].Kind() == types.MethodExpr && len(args) > 0 && args[0].x != nil {
		// Imported methods have no local parameter to bind. Keep the
		// receiver on the expression, including calls through aliases.
		if c.unlockReceivers == nil {
			c.unlockReceivers = make(map[*ast.SelectorExpr][]binding)
		}
		if !slices.Contains(c.unlockReceivers[sel], args[0]) {
			c.unlockReceivers[sel] = append(c.unlockReceivers[sel], args[0])
		}
	}
	if sel := c.interfaceMethod(target); sel != nil {
		skip := 0
		if sel.Kind() == types.MethodExpr {
			skip = 1 // receiver precedes the method parameters
		}
		changed := false
		c.implementations(sel.Obj().(*types.Func), func(_ *ast.FuncDecl, sig *types.Signature) {
			if skip != 0 && c.bindParam(sig.Recv(), receiverBinding(sel, target, args[0])) {
				changed = true
			}
			if c.bindParams(sig, args[skip:], spread) {
				changed = true
			}
		})
		return changed
	}
	if sel, ok := ast.Unparen(target).(*ast.SelectorExpr); ok {
		if s := c.info.Selections[sel]; s != nil && s.Kind() == types.MethodExpr && len(s.Index()) > 1 {
			sig := s.Obj().(*types.Func).Origin().Signature()
			changed := c.bindParam(sig.Recv(), single(sel))
			return c.bindParams(sig, args[1:], spread) || changed
		}
	}
	sig, _ := c.info.TypeOf(target).(*types.Signature)
	return c.bindParams(sig, args, spread)
}

func (c *Rewriter) bindParams(sig *types.Signature, args []binding, spread bool) bool {
	if sig == nil || sig.Params().Len() == 0 {
		return false
	}
	changed := false
	// A method expression includes its receiver as the first parameter.
	for i, arg := range args {
		p := sig.Params().At(min(i, sig.Params().Len()-1))
		arg.packed = sig.Variadic() && !spread && i >= sig.Params().Len()-1
		if c.bindParam(p, arg) {
			changed = true
		}
	}
	return changed
}

func (c *Rewriter) bindParam(p *types.Var, arg binding) bool {
	if arg.x == nil { // another position of a callback bound one argument at a time
		return false
	}
	to := p.Type()
	if arg.packed {
		to = to.Underlying().(*types.Slice).Elem()
	}
	c.views.copied(to, c.bindingType(arg))
	if p.Pkg() != c.pkg || !storedReference(p.Type()) || slices.Contains(c.values[p.Pos()], arg) {
		return false
	}
	c.values[p.Pos()] = append(c.values[p.Pos()], arg)
	return true
}

// A store changes a reference or callback through a pointer or a container.
type store struct {
	target ast.Expr
	value  binding
	mapKey bool
}

// A store into s[i][j] supplies a value at depth two in s, but
// at depth one in any slice previously assigned to s[i].
type element struct {
	depth  int
	value  binding
	mapKey bool
}

// Indirect stores can expose new targets for other stores, in either
// source order. Record only new bindings so cycles reach a fixed point.
func (c *Rewriter) bindStore(s store) bool {
	changed := false
	target := ast.Unparen(s.target)
	index, indexed := target.(*ast.IndexExpr)
	if indexed {
		target = index.X
	}
	c.sources(target, false, func(x ast.Expr, depth int) {
		v := c.variable(x)
		if indexed {
			depth++
		}
		if depth == 0 {
			if !slices.Contains(c.values[v], s.value) {
				c.values[v] = append(c.values[v], s.value)
				changed = true
			}
		} else if e := (element{depth, s.value, s.mapKey}); !slices.Contains(c.elements[v], e) {
			c.elements[v] = append(c.elements[v], e)
			changed = true
		}
	})
	return changed
}

// storage visits the variables that a write through x may reach. A
// reference assignment shares storage, while copying an array does not.
func (c *Rewriter) storage(x ast.Expr, visit func(ast.Expr)) {
	c.sources(x, false, func(x ast.Expr, _ int) { visit(x) })
}

// selections spells the path from a variable to the part of its value
// that an expression selects, the innermost selection last. Each byte
// stands for one step. A string can serve as a map key.
type selections string

const (
	selectValue selections = "v"
	selectKey   selections = "k"
	dereference selections = "*"
)

// Recursive assignments such as s = s[0] can extend a path forever.
// Stop the analysis at the limit. Dropping steps can make the path
// select a different part of a value, or miss a reference entirely.
const maxSelections = 64

// fit reports whether a value of type t can have these parts. A path
// that came through an interface or from an unrelated generic instance
// may not.
func (s selections) fit(t types.Type) bool {
	for ; len(s) > 0; s = s[:len(s)-1] {
		switch u := t.Underlying().(type) {
		case *types.Interface, *types.Signature:
			return true // any dynamic type, or an instance such as fill[int]
		case *types.Basic:
			return u.Kind() == types.UnsafePointer
		case *types.Map:
			t = u.Elem()
			if strings.HasSuffix(string(s), string(selectKey)) {
				t = u.Key()
			}
		case *types.Pointer:
			t = u.Elem()
			// An index implicitly dereferences a pointer to an array.
			if a, ok := t.Underlying().(*types.Array); ok && !strings.HasSuffix(string(s), string(dereference)) {
				t = a.Elem()
			}
		case elementType:
			t = u.Elem()
		default:
			return false
		}
	}
	return true
}

// traced identifies one step of traceValues. Reaching the same variable
// or call again with the same selections finds nothing new. Without
// this, assignments between k fields take a walk over all k! orders.
type traced struct {
	x     ast.Expr // a call or a selector, which differ by receiver
	pos   token.Pos
	index int
	keys  selections
	// follow tells apart two instances of a generic field, since only
	// one of them may hold references.
	follow bool
}

// sources follows assignments to either storage or callable values.
// Assigning through a pointer to a function variable changes only that
// variable, whereas calling the variable follows its current values.
func (c *Rewriter) sources(x ast.Expr, calls bool, visit func(ast.Expr, int)) {
	c.sourceValues(single(x), calls, visit)
}

// callees returns the functions that a call of fun can run. Keep them,
// since a function can itself come from another call, and functions that
// return each other would multiply the searches. A search that needs its
// own result uses the previous one. bindFuncs repeats until none grows.
func (c *Rewriter) callees(fun ast.Expr) []ast.Expr {
	known := c.targets[fun]
	if known == nil {
		known = new(callTargets)
		c.targets[fun] = known
	}
	if known.round != c.round {
		known.round = c.round
		c.sources(fun, true, func(target ast.Expr, _ int) {
			if !slices.Contains(known.found, target) {
				known.found = append(known.found, target)
				c.grown = true
			}
		})
	}
	return known.found
}

// tracing holds what traceValues keeps between searches.
type tracing struct {
	deep    bool // a recursive path exceeded maxSelections
	work    int  // values followed so far, see spent
	targets map[ast.Expr]*callTargets
	round   int                             // passes of bindFuncs so far
	grown   bool                            // callees found another target in this round
	returns map[*ast.BlockStmt][][]binding  // operands of the return statements
	pulled  map[*ast.CallExpr][]pulledValue // values that a call of iter.Pull takes from its iterator
}

type callTargets struct {
	round int // the round of bindFuncs that last searched for them
	found []ast.Expr
}

// sourceValues is sources for one part of an expression. The search
// keeps the enclosing selection path for the result of a call, not for
// the function, which can itself come from an indexed element.
func (c *Rewriter) sourceValues(root binding, calls bool, found func(ast.Expr, int)) {
	c.traceValues(search{calls: calls, found: found}, root)
}

// dynamicTypes visits the values of concrete type that an interface
// value x can hold.
func (c *Rewriter) dynamicTypes(x binding, visit func(binding)) {
	c.traceValues(search{concrete: visit}, x)
}

// search says what traceValues looks for.
type search struct {
	calls  bool       // follow functions instead of storage
	copies bool       // also follow values that share no storage
	keys   selections // the part of the value to start from
	// found gets each variable or function on the way and the number of
	// selections that remain there.
	found func(ast.Expr, int)
	// concrete gets the values of concrete type that an interface can
	// hold. The search does not go beyond them.
	concrete func(binding)
	// unbound is called where a value enters the package.
	unbound func()
	// made gets each call outside the package that returns the value.
	made func(*ast.CallExpr)
}

func (c *Rewriter) traceValues(s search, root binding) {
	calls, copies, keys, concrete := s.calls, s.copies, s.keys, s.concrete
	found := func(x ast.Expr, indexes int) {
		if s.found != nil {
			s.found(x, indexes)
		}
	}
	unbound := func(call *ast.CallExpr) {
		if s.unbound != nil {
			s.unbound()
		}
		if s.made != nil && call != nil {
			s.made(call)
		}
	}
	var walk func(binding)
	// An interface may hold several unrelated functions. Only a source
	// compatible with the call can supply its parameters or results.
	var want *types.Signature
	if t := c.bindingType(root); calls && t != nil {
		want, _ = t.Underlying().(*types.Signature)
	}
	// Another path through the same variable may select a map key.
	seen := map[traced]bool{}
	enter := func(v traced) bool {
		v.keys = keys
		if seen[v] {
			return false
		}
		seen[v] = true
		return true
	}
	// Replacing an element does not write through its value. Follow
	// that value only when a later index selects it.
	element := func(value binding, depth int, key bool) {
		if len(keys) < depth || (keys[len(keys)-depth:len(keys)-depth+1] == selectKey) != key {
			return
		}
		old := keys
		keys = keys[:len(keys)-depth]
		t := c.bindingType(value)
		if copies || t == nil || concrete != nil || sharesElement(t, len(keys), calls) {
			walk(value)
		}
		keys = old
	}
	elements := func(values []ast.Expr) {
		for _, value := range values {
			if kv, ok := value.(*ast.KeyValueExpr); ok {
				element(single(kv.Key), 1, true)
				value = kv.Value
			}
			element(single(value), 1, false)
		}
	}
	selectElement := func(b binding, kind selections) {
		if b.mapKey {
			kind = selectKey
		}
		old := keys
		keys += kind
		walk(binding{x: b.x, index: b.index})
		keys = old
	}
	walk = func(b binding) {
		if c.spent(keys) {
			return
		}
		x := b.x
		if concrete != nil && len(keys) == 0 {
			if t := c.bindingType(b); t != nil && !types.IsInterface(t) {
				concrete(b)
				return
			}
		}
		if b.packed {
			b.packed = false
			element(b, 1, false)
			return
		}
		if b.element != nil {
			selectElement(b, selectValue)
			return
		}
		if want != nil && len(keys) == 0 {
			if t := c.bindingType(b); t != nil {
				if sig, ok := t.Underlying().(*types.Signature); ok && !gosource.MayMatchMethod(want, sig) {
					return
				}
			}
		}
		switch e := ast.Unparen(x).(type) {
		case *ast.FuncLit:
			if calls {
				found(e, len(keys))
			}
		case *ast.IndexListExpr:
			walk(single(e.X))
		case *ast.SliceExpr:
			walk(single(e.X))
		case *ast.StarExpr:
			selectElement(single(e.X), dereference)
		case *ast.IndexExpr:
			selectElement(single(e.X), selectValue)
		case *ast.CompositeLit:
			if literalContainer(c.info.TypeOf(e)) != nil {
				elements(e.Elts)
			}
		case *ast.TypeAssertExpr:
			walk(single(e.X))
		case *ast.UnaryExpr:
			switch e.Op {
			case token.AND:
				// Taking &p already marks p. Writing to it cannot
				// reach the old pointer value stored there.
				if copies || calls || len(keys) > 0 {
					old := keys
					keys = selections(strings.TrimSuffix(string(keys), string(dereference)))
					walk(single(e.X))
					keys = old
				}
			case token.ARROW:
				selectElement(single(e.X), selectValue)
			}
		case *ast.CallExpr:
			switch {
			case c.info.Types[e.Fun].IsType(),
				typeutil.Callee(c.info, e) == types.Unsafe.Scope().Lookup("SliceData"),
				typeutil.Callee(c.info, e) == types.Unsafe.Scope().Lookup("Slice"):
				walk(single(e.Args[0]))
			case typeutil.Callee(c.info, e) == types.Universe.Lookup("new"):
				arg := e.Args[0]
				if c.info.Types[arg].IsType() || len(keys) == 0 {
					return
				}
				if strings.HasSuffix(string(keys), string(dereference)) {
					element(single(arg), 1, false)
				} else if sharesElement(c.info.TypeOf(arg), len(keys), calls) {
					walk(single(arg)) // implicit dereference of an array pointer
				}
			case typeutil.Callee(c.info, e) == types.Universe.Lookup("append"):
				if c.keepsStorage(e, otherOp, len(keys)) {
					walk(single(e.Args[0]))
				}
				for _, value := range c.sliceValues(e) {
					element(value, 1, false)
				}
			default:
				call := traced{x: e, index: b.index, keys: keys}
				if !enter(call) {
					return
				}
				callees := c.callees(e.Fun)
				if len(callees) == 0 {
					unbound(e)
				}
				for _, fun := range callees {
					if lit, ok := fun.(*ast.FuncLit); ok {
						if lit.Type != nil { // the synthetic yield has no result storage
							c.resultValues(lit.Type, lit.Body, b.index, walk)
						}
					} else if s := c.interfaceMethod(fun); s != nil {
						known := false
						c.implementations(s.Obj().(*types.Func), func(fn *ast.FuncDecl, _ *types.Signature) {
							known = true
							if fn.Body != nil {
								c.resultValues(fn.Type, fn.Body, b.index, walk)
							}
						})
						if !known {
							unbound(e)
						}
					} else if fn := c.decls[c.variable(fun)]; fn != nil && fn.Body != nil {
						c.resultValues(fn.Type, fn.Body, b.index, walk)
					} else if pull, ok := fun.(*ast.CallExpr); ok && c.pulled[pull] != nil {
						for _, v := range c.pulled[pull] {
							if v.index == b.index {
								walk(v.value)
							}
						}
					} else if len(e.Args) == 0 {
						unbound(e)
					} else if views(c.info, fun) {
						// The first selection of a list of parts picks a part.
						if len(keys) > 0 || !nestedReference(c.info.TypeOf(e)) {
							for _, arg := range c.assigned(e.Args) {
								if t := c.bindingType(arg); t == nil || sharesStorage(t) {
									walk(arg)
								}
							}
						}
					} else {
						op := c.collectionTarget(fun)
						if op == otherOp {
							unbound(e)
						}
						if op.transfers() {
							for _, src := range c.elements[e.Lparen] {
								element(src.value, src.depth, src.mapKey)
							}
						}
						switch {
						case op == clipOp || (op == growOp || op.writes()) && c.keepsStorage(e, op, len(keys)):
							walk(single(e.Args[0]))
						case op == selectOp:
							selectElement(single(e.Args[0]), selectValue)
						case op == concatOp:
							if len(keys) > 0 {
								for _, src := range c.assigned(e.Args) {
									if e.Ellipsis.IsValid() {
										selectElement(src, selectValue)
									} else {
										walk(src)
									}
								}
							}
						case op == cloneOp:
							// A shallow copy keeps references in the elements.
							if len(keys) > 0 {
								walk(single(e.Args[0]))
							}
						case op.iterator(), op == pullOp && b.index == 0:
							if calls {
								found(e, len(keys))
							}
						}
					}
				}
			}
		case *ast.Ident, *ast.SelectorExpr:
			v := c.variable(x)
			t := c.info.TypeOf(x)
			// A named result declaration may lack a type.
			follow := copies || t == nil || sharesElement(t, len(keys), calls)
			step := traced{pos: v, follow: follow}
			id, _ := e.(*ast.Ident)
			sel, field := e.(*ast.SelectorExpr)
			if field {
				// A selector can reach the same field on different receivers.
				id, step = sel.Sel, traced{x: sel}
			}
			if t != nil && !keys.fit(t) || !enter(step) {
				return
			}
			_, function := c.info.Uses[id].(*types.Func)
			if !calls || c.decls[v] != nil || function {
				found(x, len(keys))
			}
			if !calls && function {
				if sel := c.interfaceMethod(x); sel != nil && len(sel.Index()) > 1 {
					for _, value := range c.values[embeddedReceiver(sel).Pos()] {
						walk(value)
					}
				}
			}
			// A variable of a known library does not hold our values
			// unless this package stores one. A field of type any does,
			// such as the Value of a list.Element.
			bound := function
			if v, ok := c.info.Uses[id].(*types.Var); ok && v.Pkg() != c.pkg && libraryOf(v.Pkg()) != nil {
				iface, ok := v.Type().Underlying().(*types.Interface)
				bound = !ok || !v.IsField() || iface.NumMethods() > 0
			}
			c.eachField(x, func(pos token.Pos) {
				bound = bound || len(c.values[pos])+len(c.elements[pos]) > 0
				if field && !enter(traced{pos: pos, follow: follow}) {
					return
				}
				for _, e := range c.elements[pos] {
					if c.exhausted() {
						return
					}
					element(e.value, e.depth, e.mapKey)
				}
				if follow {
					for _, value := range c.values[pos] {
						if c.exhausted() {
							return
						}
						walk(value)
					}
				}
			})
			if !bound {
				unbound(nil)
			}
		}
	}
	walk(root)
}

// A copied carrier may use another declaration of this field. Storage
// aliases and callbacks must see the same assignments in every view.
func (c *Rewriter) eachField(x ast.Expr, visit func(token.Pos)) {
	if sel, ok := ast.Unparen(x).(*ast.SelectorExpr); ok {
		if field, ok := c.info.Uses[sel.Sel].(*types.Var); ok && field.IsField() {
			for _, other := range c.views.shared.group(field.Origin()) {
				visit(other.Pos())
			}
			return
		}
	}
	visit(c.variable(x))
}

// An array copy still shares the storage of its reference elements.
func sharesElement(t types.Type, indexes int, calls bool) bool {
	for range indexes {
		array, ok := t.Underlying().(*types.Array)
		if !ok {
			break
		}
		t = array.Elem()
	}
	_, fn := t.Underlying().(*types.Signature)
	return calls && fn || sharesStorage(t)
}

func sharesStorage(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Basic:
		return u.Kind() == types.UnsafePointer
	case *types.Pointer, *types.Slice, *types.Map, *types.Chan, *types.Interface:
		return true
	}
	return false
}

// views reports whether fun is a library function that returns a part
// or a wrapper of its arguments.
func views(info *types.Info, fun ast.Expr) bool {
	fn := typeutil.StaticCallee(info, &ast.CallExpr{Fun: fun})
	if fn == nil || fn.Pkg() == nil {
		return false
	}
	lib := libraryOf(fn.Pkg())
	return lib != nil && listed(fn, lib.views)
}

func nestedReference(t types.Type) bool {
	u, ok := t.Underlying().(elementType)
	return ok && storedReference(u.Elem())
}

// A copied struct or array can retain references in any of its parts.
func storedReference(t types.Type) bool {
	return copiedPart(t, nil, func(t types.Type) bool { return sharesStorage(t) || holdsFunc(t) })
}

// copiedPart searches the fields and leaves copied with a value. The
// same struct can occur at exponentially many paths. Check every field
// declaration but descend into each type only once.
func copiedPart(t types.Type, field func(*types.Var) bool, leaf func(types.Type) bool) bool {
	seen := map[types.Type]bool{}
	var visit func(types.Type) bool
	visit = func(t types.Type) bool {
		if seen[t] {
			return false
		}
		seen[t] = true
		switch u := t.Underlying().(type) {
		case *types.Array:
			return u.Len() > 0 && visit(u.Elem())
		case *types.Struct:
			for f := range u.Fields() {
				if field != nil && field(f) || visit(f.Type()) {
					return true
				}
			}
			return false
		}
		return leaf != nil && leaf(t)
	}
	return visit(t)
}

// sliceValues describes the elements written by append or copy. A
// spread or copy supplies an element of the source, not the slice itself.
func (c *Rewriter) sliceValues(call *ast.CallExpr) []binding {
	args := c.assigned(call.Args)
	dst := c.bindingType(args[0])
	elem := dst // a generic slice can keep references
	if s, ok := dst.Underlying().(*types.Slice); ok {
		elem = s.Elem()
	}
	if call.Ellipsis.IsValid() || typeutil.Callee(c.info, call) == types.Universe.Lookup("copy") {
		src := c.bindingType(args[1])
		args[1].element = elem
		if s, ok := src.Underlying().(*types.Slice); ok {
			args[1].element = s.Elem()
		}
	}
	for _, src := range args[1:] {
		c.views.copied(elem, c.bindingType(src))
	}
	if !storedReference(elem) {
		return nil
	}
	return args[1:]
}

// sliceStore reports whether a builtin call may write elements into its
// first argument. A full slice with no spare capacity forces append to
// allocate, and copy cannot write through a zero length slice.
func (c *Rewriter) sliceStore(call *ast.CallExpr) bool {
	switch typeutil.Callee(c.info, call) {
	case types.Universe.Lookup("copy"):
		args := c.assigned(call.Args)
		return !c.emptySlice(args[0].x) && !c.emptySlice(args[1].x)
	case types.Universe.Lookup("append"):
		if len(c.assigned(call.Args)) < 2 || call.Ellipsis.IsValid() && c.emptySlice(call.Args[1]) {
			return false
		}
		return !c.allocatesOnWrite(call, otherOp)
	}
	return false
}

// A full destination forces a new backing array on the first insertion.
// A replacement can still overwrite the removed range. The builtin
// append has no collection operation and uses otherOp.
func (c *Rewriter) allocatesOnWrite(call *ast.CallExpr, op collectionOp) bool {
	switch op {
	case otherOp, insertOp, appendSeqOp, growOp:
	case replaceOp:
		if len(call.Args) < 3 || !c.sameBound(call.Args[1], call.Args[2]) {
			return false
		}
	default:
		return false
	}
	switch dst := ast.Unparen(c.sliceInit(call.Args[0])).(type) {
	case *ast.SliceExpr:
		return dst.Slice3 && c.sameBound(dst.High, dst.Max)
	case *ast.CallExpr:
		return c.collectionTarget(dst.Fun) == clipOp
	}
	return false
}

// Even a forced allocation copies the old elements. An empty insertion
// also keeps the original backing array, including through a spread.
func (c *Rewriter) keepsStorage(call *ast.CallExpr, op collectionOp, indexes int) bool {
	if !c.allocatesOnWrite(call, op) {
		return true
	}
	if indexes > 0 && !c.emptySlice(call.Args[0]) {
		return true
	}
	if call.Ellipsis.IsValid() {
		return !c.nonemptySlice(call.Args[len(call.Args)-1])
	}
	switch op {
	case insertOp:
		return len(call.Args) == 2
	case replaceOp:
		return len(call.Args) == 3
	case growOp:
		if len(call.Args) == 2 {
			n := c.info.Types[call.Args[1]].Value
			return n == nil || constant.Sign(n) <= 0
		}
		return true
	case appendSeqOp:
		// Values captures the slice header. Map entries, by contrast,
		// can disappear before an iterator starts.
		if len(call.Args) == 2 {
			if seq, ok := ast.Unparen(call.Args[1]).(*ast.CallExpr); ok && c.collectionTarget(seq.Fun) == valuesOp {
				if _, slice := c.info.TypeOf(seq.Args[0]).Underlying().(*types.Slice); slice {
					return !c.nonemptySlice(seq.Args[0])
				}
			}
		}
		return true
	}
	return len(call.Args) == 1
}

func (c *Rewriter) nonemptySlice(x ast.Expr) bool {
	x = c.sliceInit(x)
	if v := c.info.Types[x].Value; v != nil && v.Kind() == constant.String {
		return constant.StringVal(v) != ""
	}
	switch s := ast.Unparen(x).(type) {
	case *ast.CompositeLit:
		return len(s.Elts) > 0
	case *ast.CallExpr:
		if typeutil.Callee(c.info, s) == types.Universe.Lookup("make") && len(s.Args) >= 2 {
			v := c.info.Types[s.Args[1]].Value
			return v != nil && constant.Sign(v) > 0
		}
	}
	return false
}

// A lone assignment may be conditional, leaving the slice nil. Only a
// declaration initializes the header on every path to its uses. Look for
// reassignment and escaped headers after binding all files.
func (c *Rewriter) sliceInit(x ast.Expr) ast.Expr {
	if id, ok := ast.Unparen(x).(*ast.Ident); ok && c.elements != nil {
		if v, ok := c.info.Uses[id].(*types.Var); ok && v.Kind() == types.LocalVar && !c.addressed[v.Pos()] {
			_, slice := v.Type().Underlying().(*types.Slice)
			if values := c.values[v.Pos()]; slice && len(values) == 1 && values[0].initial && values[0].element == nil {
				x = values[0].x
			}
		}
	}
	return x
}

func (c *Rewriter) emptySlice(x ast.Expr) bool {
	x = c.sliceInit(x)
	if c.info.Types[x].IsNil() {
		return true
	}
	if v := c.info.Types[x].Value; v != nil && v.Kind() == constant.String {
		return constant.StringVal(v) == ""
	}
	switch s := ast.Unparen(x).(type) {
	case *ast.SliceExpr:
		return c.sameBound(s.Low, s.High)
	case *ast.CompositeLit:
		return len(s.Elts) == 0
	case *ast.CallExpr:
		if c.info.Types[s.Fun].IsType() && len(s.Args) == 1 {
			return c.info.Types[s.Args[0]].IsNil()
		}
		return typeutil.Callee(c.info, s) == types.Universe.Lookup("make") && len(s.Args) >= 2 && c.sameBound(nil, s.Args[1])
	}
	return false
}

func (c *Rewriter) sameBound(low, high ast.Expr) bool {
	a, b := c.info.Types[low].Value, c.info.Types[high].Value
	if low == nil {
		a = constant.MakeInt64(0)
	}
	return a != nil && b != nil && constant.Compare(a, token.EQL, b)
}

// Assign each result only to its corresponding target. A yield call
// can bind the same targets on successive passes through the stores.
func (f *Rewriter) assign(targets []ast.Expr, values []binding, pending *bindings) bool {
	changed := false
	for i, x := range targets {
		if x == nil || i >= len(values) {
			continue
		}
		value := values[i]
		f.views.copied(f.info.TypeOf(x), f.bindingType(value))
		switch ast.Unparen(x).(type) {
		case *ast.StarExpr, *ast.IndexExpr:
			record := func(s store) {
				if f.elements == nil {
					pending.stores = append(pending.stores, s)
				} else if f.bindStore(s) {
					changed = true
				}
			}
			if indexed, ok := ast.Unparen(x).(*ast.IndexExpr); ok && storedReference(f.info.TypeOf(indexed.Index)) {
				record(store{x, single(indexed.Index), true})
			}
			if storedReference(f.info.TypeOf(x)) {
				record(store{x, value, false})
			}
		default:
			v := f.variable(x)
			_, ident := x.(*ast.Ident)
			value.initial = ident && v == x.Pos()
			if v.IsValid() && !slices.Contains(f.values[v], value) {
				f.values[v] = append(f.values[v], value)
				changed = true
			}
		}
	}
	return changed
}

// bind records callbacks even when a caller or constructor in another
// file supplies them.
func (f *funcs) bind(file ast.Node, pending *bindings) {
	ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
		switch n := n.(type) {
		case *ast.UnaryExpr:
			if n.Op == token.AND {
				f.addressed[f.variable(n.X)] = true
			}
		case *ast.SelectorExpr:
			// A method value binds the receiver even if it is called later.
			if s := f.info.Selections[n]; s != nil && s.Kind() == types.MethodVal {
				method := s.Obj().(*types.Func)
				if _, ptr := method.Signature().Recv().Type().Underlying().(*types.Pointer); ptr {
					f.addressed[f.variable(n.X)] = true
				}
				receiver := receiverBinding(s, n, single(n.X))
				if f.interfaceMethod(n) != nil {
					f.implementations(method, func(_ *ast.FuncDecl, sig *types.Signature) {
						f.bindParam(sig.Recv(), receiver)
					})
				} else {
					f.bindParam(method.Origin().Signature().Recv(), receiver)
				}
			}
		case *ast.CallExpr:
			switch typeutil.Callee(f.info, n) {
			case types.Universe.Lookup("append"), types.Universe.Lookup("copy"):
				pending.builtins = append(pending.builtins, n)
			}
			if len(n.Args) == 0 || f.info.Types[n.Fun].IsType() || f.info.Types[n.Fun].IsBuiltin() {
				break
			}
			fn, direct := typeutil.Callee(f.info, n).(*types.Func)
			_, literal := ast.Unparen(n.Fun).(*ast.FuncLit)
			op := collection(fn)
			if literal || direct && !op.transfers() && !op.callback() {
				f.bindArgs(n.Fun, f.assigned(n.Args), n.Ellipsis.IsValid())
			} else {
				pending.calls = append(pending.calls, pendingCall{call: n})
			}
		case *ast.TypeAssertExpr:
			a := assertion{x: n.X}
			record := func(t ast.Expr) {
				if to := f.info.TypeOf(t); structLiteral(to) {
					a.to = append(a.to, to)
				}
			}
			if n.Type != nil {
				record(n.Type)
			} else if sw, ok := stack[len(stack)-2].(*ast.TypeSwitchStmt); ok {
				for _, clause := range sw.Body.List {
					for _, typ := range clause.(*ast.CaseClause).List {
						record(typ)
					}
				}
			}
			if a.to != nil {
				pending.assertions = append(pending.assertions, a)
			}
		case *ast.AssignStmt:
			f.assign(n.Lhs, f.assigned(n.Rhs), pending)
		case *ast.ValueSpec:
			var names []ast.Expr
			for _, name := range n.Names {
				names = append(names, name)
			}
			values := f.assigned(n.Values)
			if n.Type != nil {
				for _, value := range values {
					f.views.copied(f.info.TypeOf(n.Type), f.bindingType(value))
				}
			}
			f.assign(names, values, pending)
		case *ast.ReturnStmt:
			if len(n.Results) > 0 {
				f.returnViews(stack, f.assigned(n.Results))
			}
		case *ast.SendStmt:
			if ch, ok := f.info.TypeOf(n.Chan).Underlying().(*types.Chan); ok {
				f.views.copied(ch.Elem(), f.info.TypeOf(n.Value))
			}
			// A send supplies one element of a channel, just as a
			// store supplies one element of a slice. Both can alias.
			if storedReference(f.info.TypeOf(n.Value)) {
				pending.stores = append(pending.stores, store{&ast.IndexExpr{X: n.Chan}, single(n.Value), false})
			}
		case *ast.RangeStmt:
			if rangeCalls(f.info.TypeOf(n.X)) {
				pending.iterate(single(n.X), func(i int, value binding) bool {
					x := n.Key
					if i == 1 {
						x = n.Value
					}
					return f.assign([]ast.Expr{x}, []binding{value}, pending)
				})
				break
			}
			rangeBindings(n, f.info.TypeOf(n.X), func(dst ast.Expr, value binding) {
				f.assign([]ast.Expr{dst}, []binding{value}, pending)
			})
		case *ast.CompositeLit:
			t := f.info.TypeOf(n)
			if ptr, ok := t.Underlying().(*types.Pointer); ok {
				t = ptr.Elem()
			}
			if st, ok := literalShape(t).(*types.Struct); ok {
				if param, ok := types.Unalias(t).(*types.TypeParam); ok {
					if pending.literals == nil {
						pending.literals = map[*types.TypeParam]*types.Struct{}
					}
					pending.literals[param] = st
				}
				for i, value := range n.Elts {
					field := st.Field(i)
					if kv, keyed := value.(*ast.KeyValueExpr); keyed {
						field = f.info.Uses[kv.Key.(*ast.Ident)].(*types.Var)
						value = kv.Value
					}
					f.views.copied(field.Type(), f.info.TypeOf(value))
					v := field.Pos()
					f.values[v] = append(f.values[v], single(value))
				}
			} else if u := literalContainer(t); u != nil {
				for _, value := range n.Elts {
					if kv, ok := value.(*ast.KeyValueExpr); ok {
						if m, ok := u.(*types.Map); ok {
							f.views.copied(m.Key(), f.info.TypeOf(kv.Key))
						}
						value = kv.Value
					}
					f.views.copied(u.Elem(), f.info.TypeOf(value))
				}
			}
		}
		return true
	})
}

// A well-typed collection literal has one element shape even if the
// literal type is a type parameter with an interface constraint.
func literalContainer(t types.Type) elementType {
	u, _ := literalShape(t).(elementType)
	return u
}

// A union can include alternatives ruled out by another embedding.
// Ask go/types whether every type allowed by the full constraint has
// the candidate underlying type, including through nested interfaces.
func literalShape(t types.Type) types.Type {
	var found types.Type
	gosource.SomeTerm(t, func(u types.Type) bool {
		switch u.(type) {
		case *types.Array, *types.Slice, *types.Map, *types.Struct:
			if u != t.Underlying() {
				shape := types.NewUnion([]*types.Term{types.NewTerm(true, u)})
				if !types.Satisfies(t, types.NewInterfaceType(nil, []types.Type{shape}).Complete()) {
					return false
				}
			}
			found = u
			return true
		}
		return false
	})
	return found
}

// A range assigns a map key, channel receive or container element.
// Preserve its type for implicit struct copies, including through a
// generic constraint. Numeric indexes never carry references.
func rangeBindings(n *ast.RangeStmt, t types.Type, visit func(ast.Expr, binding)) {
	switch u := t.Underlying().(type) {
	case *types.Interface:
		for e := range u.EmbeddedTypes() {
			rangeBindings(n, e, visit)
		}
	case *types.Union:
		for term := range u.Terms() {
			rangeBindings(n, term.Type(), visit)
		}
	case *types.Pointer:
		if a, ok := u.Elem().Underlying().(*types.Array); ok {
			rangeBindings(n, a, visit)
		}
	case *types.Chan:
		visit(n.Key, binding{x: n.X, element: u.Elem()})
	case *types.Map:
		visit(n.Key, binding{x: n.X, element: u.Key(), mapKey: true})
		visit(n.Value, binding{x: n.X, element: u.Elem()})
	case elementType: // array or slice
		visit(n.Value, binding{x: n.X, element: u.Elem()})
	}
}

// Return expressions are assigned to the result types of the
// innermost function, including unnamed results.
func (f *funcs) returnViews(stack []ast.Node, values []binding) {
	for _, node := range slices.Backward(stack) {
		var typ *ast.FuncType
		switch n := node.(type) {
		case *ast.FuncDecl:
			typ = n.Type
		case *ast.FuncLit:
			typ = n.Type
		default:
			continue
		}
		i := 0
		for _, field := range typ.Results.List {
			for range max(1, len(field.Names)) {
				f.views.copied(f.info.TypeOf(field.Type), f.bindingType(values[i]))
				i++
			}
		}
		return
	}
}

// An indirect call skips its callback arguments only when every
// assignment to the variable names a known goroutine launcher.
func (f *funcs) launches(x ast.Expr) bool {
	if fn := typeutil.StaticCallee(f.info, &ast.CallExpr{Fun: x}); fn != nil {
		return spawns(fn)
	}
	if call, ok := ast.Unparen(x).(*ast.CallExpr); ok && f.info.Types[call.Fun].IsType() {
		return f.launches(call.Args[0])
	}
	switch e := ast.Unparen(x).(type) {
	case *ast.Ident:
		// Parameters and package variables may receive synchronous
		// functions from callers that this package cannot see.
		v, ok := f.info.Uses[e].(*types.Var)
		return ok && v.Kind() == types.LocalVar && f.launcherBindings(v.Pos())
	case *ast.SelectorExpr:
		sel := f.info.Selections[e]
		if sel == nil || sel.Kind() != types.FieldVal || !f.localHolder(e.X, map[token.Pos]bool{}) {
			return false
		}
		known := false
		for _, field := range f.views.shared.group(sel.Obj().(*types.Var).Origin()) {
			v := field.Pos()
			if f.addressed[v] {
				return false
			}
			if len(f.values[v]) != 0 {
				if !f.launcherBindings(v) {
					return false
				}
				known = true
			}
		}
		return known
	}
	return false
}

// A parameter or opaque constructor could supply a synchronous function
// without an assignment to the field anywhere in this package.
func (f *funcs) localHolder(x ast.Expr, active map[token.Pos]bool) bool {
	switch e := ast.Unparen(x).(type) {
	case *ast.CompositeLit:
		return true
	case *ast.UnaryExpr:
		return e.Op == token.AND && f.localHolder(e.X, active)
	case *ast.Ident:
		v, ok := f.info.Uses[e].(*types.Var)
		if !ok || v.Kind() != types.LocalVar || active[v.Pos()] || f.addressed[v.Pos()] {
			return false
		}
		active[v.Pos()] = true
		defer delete(active, v.Pos())
		for _, b := range f.values[v.Pos()] {
			if b.element != nil || b.packed || !f.localHolder(b.x, active) {
				return false
			}
		}
		return true
	}
	return false
}

func (f *funcs) launcherBindings(v token.Pos) bool {
	if known, found := f.launchers[v]; found {
		return known
	}
	if len(f.values[v]) == 0 || f.addressed[v] {
		return false
	}
	if f.launchers == nil {
		f.launchers = make(map[token.Pos]bool)
	}
	f.launchers[v] = false // stop a cycle of assignments
	for _, b := range f.values[v] {
		if b.element != nil || b.packed || !f.launches(b.x) {
			return false
		}
	}
	f.launchers[v] = true
	return true
}

// A local function variable with one unescaped binding has the
// argument behavior of its initializer.
func (f *funcs) callable(x ast.Expr) ast.Expr {
	seen := map[token.Pos]bool{}
	for {
		id, _ := ast.Unparen(x).(*ast.Ident)
		v, _ := f.info.Uses[id].(*types.Var)
		if v == nil || v.Kind() != types.LocalVar || f.addressed[v.Pos()] || seen[v.Pos()] {
			return x
		}
		values := f.values[v.Pos()]
		if len(values) != 1 || values[0].element != nil || values[0].packed {
			return x
		}
		seen[v.Pos()] = true
		x = values[0].x
	}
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
			if rangeCalls(f.info.TypeOf(n.X)) {
				f.run(n.X, yield)
			}
		case *ast.GoStmt:
			call, runs = n.Call, false
		case *ast.CallExpr:
			call = n
			fun := f.info.Types[n.Fun]
			runs = !fun.IsType() && !fun.IsBuiltin() && !f.launches(n.Fun)
		}
		if call == nil {
			return true
		}
		if runs {
			f.run(call.Fun, yield)
		}
		// Local bodies already follow calls through their bound
		// parameters. Only opaque calls may invoke every argument.
		target := f.callable(call.Fun)
		_, literal := ast.Unparen(target).(*ast.FuncLit)
		fn := typeutil.StaticCallee(f.info, &ast.CallExpr{Fun: target})
		op := collection(fn)
		if runs && !literal && (fn == nil || !f.hasBody(fn)) && !f.implicitCalls(fn, call, yield) {
			if fn == nil && len(call.Args) > 0 {
				// Any target of an indirect call may dispatch methods on
				// these operands. Other targets can still call callbacks.
				f.sources(call.Fun, true, func(target ast.Expr, _ int) {
					callee := typeutil.StaticCallee(f.info, &ast.CallExpr{Fun: target})
					f.implicitCalls(callee, call, yield)
				})
			}
			opaque := f.opaqueCalls(call)
			for _, o := range opaque {
				if !o.saved && !f.launches(o.target) {
					f.opaqueUnlocks(&o, call, yield)
				}
			}
			args := f.assigned(call.Args)
			for i, arg := range args {
				if op == otherOp && f.passesFunc(opaque, i) || op.invokes(i, len(args)) {
					f.followValue(arg, nil, yield)
				}
			}
		}
		for _, arg := range call.Args {
			f.unlockCalls(arg, yield)
		}
		// go and defer compute the function right away, too.
		f.unlockCalls(call.Fun, yield)
		return false
	})
}

// passesFunc reports whether argument i can hold a function that one of
// the targets calls. A known library only calls a parameter that is one.
func (f *funcs) passesFunc(targets []opaqueCall, i int) bool {
	for _, o := range targets {
		if o.saved {
			continue
		}
		if o.lib == nil {
			return true
		}
		if funcParam(o.fn, i) && !resultCalls(o.fn) {
			return true
		}
	}
	return len(targets) == 0
}

// funcParam reports whether fn or its result can call argument i.
func funcParam(fn *types.Func, i int) bool {
	if listed(fn, libraryOf(fn.Pkg()).runs) {
		return true
	}
	params := fn.Signature().Params()
	if params.Len() == 0 {
		return false
	}
	t := params.At(min(i, params.Len()-1)).Type()
	if s, ok := t.Underlying().(*types.Slice); ok && fn.Signature().Variadic() {
		t = s.Elem()
	}
	_, ok := t.Underlying().(*types.Signature)
	return ok
}

// rangeCalls reports whether range can invoke its operand. One embedded
// constraint that excludes functions is enough to rule out an iterator,
// but every alternative in a union must do so.
func rangeCalls(t types.Type) bool {
	switch u := t.Underlying().(type) {
	case *types.Interface:
		for e := range u.EmbeddedTypes() {
			if !rangeCalls(e) {
				return false
			}
		}
	case *types.Union:
		for term := range u.Terms() {
			if rangeCalls(term.Type()) {
				return true
			}
		}
		return false
	case *types.Array, *types.Slice, *types.Map, *types.Chan, *types.Pointer, *types.Basic:
		return false
	}
	return true
}

// knownResult reports whether we can inspect the body or know the
// returned value cannot invoke a stored callback.
func (f *funcs) knownResult(fn *types.Func) bool {
	return f.hasBody(fn) || resultCalls(fn)
}

// resultCalls reports whether the library leaves callbacks to the result.
// Iterators call yield and possibly a predicate, as in bytes.FieldsFuncSeq.
func resultCalls(fn *types.Func) bool {
	if collection(fn.Origin()).iterator() {
		return true
	}
	lib := libraryOf(fn.Pkg())
	return lib != nil && listed(fn, lib.results)
}

// run passes to yield the unlock calls that x makes when something calls it,
// or calls a function that it holds.
func (f *funcs) run(x ast.Expr, yield func(sel *ast.SelectorExpr)) {
	for _, value := range f.assigned([]ast.Expr{x}) {
		f.followValue(value, nil, yield)
	}
}

// follow also checks the returned functions when the caller uses the
// result as a function. Merely storing an unlock must leave the lock held.
func (f *funcs) follow(x ast.Expr, path []int, yield func(sel *ast.SelectorExpr)) {
	f.followValue(single(x), path, yield)
}

// Shared assignments can repeat a search. Only prune a repeated path
// when it selects the same call results or the same keys and elements.
func seenPath[K, V comparable](seen map[K][][]V, key K, path []V) bool {
	for _, old := range seen[key] {
		if slices.Equal(old, path) {
			return true
		}
	}
	seen[key] = append(seen[key], slices.Clone(path))
	return false
}

func (f *funcs) followValue(value binding, path []int, yield func(sel *ast.SelectorExpr)) {
	x := value.x
	if value.mapKey {
		// Follow only the selected keys, including later stores and aliases.
		if holdsFunc(value.element) {
			found := false
			f.sourceValues(value, true, func(target ast.Expr, _ int) {
				found = true
				f.follow(target, path, yield)
			})
			if !found && f.unknown == nil {
				f.unknown = x
			}
		}
		return
	}
	// A channel can also supply a callback through a range variable.
	if t := f.info.TypeOf(x); t != nil {
		if c, ok := t.Underlying().(*types.Chan); ok && holdsFunc(c.Elem()) {
			f.receive(x, path, yield)
			return
		}
	}
	switch x := ast.Unparen(x).(type) {
	case *ast.FuncLit:
		f.unlockCalls(x.Body, yield)
		if len(path) > 0 {
			f.results(x.Type, x.Body, path, yield)
		}
	case *ast.CallExpr:
		target := f.callable(x.Fun)
		fn := typeutil.StaticCallee(f.info, &ast.CallExpr{Fun: target})
		op := collection(fn)
		if op.iterator() && op != partsOp {
			return // range calls the iterator, not the callbacks it yields
		}
		if spawns(fn) {
			return // the stop function of context.AfterFunc runs nothing
		}
		if op == pullOp {
			// Both functions run the iterator, and next returns its values.
			f.run(x.Args[0], yield)
			if last := len(path) - 1; last >= 0 {
				for _, v := range f.pulled[x] {
					if value.index == 0 && v.index == path[last] {
						f.followValue(v.value, path[:last], yield)
					}
				}
			}
			return
		}
		// The function in the result can come from anywhere in the call.
		if holdsFunc(f.bindingType(value)) {
			// A recursive callback type can admit arbitrarily many
			// calls, as in g = g(). Stop if the chain keeps growing.
			prev := f.pending[x]
			if prev > 0 && prev < len(path)+1 {
				if f.unknown == nil {
					f.unknown = x
				}
				return
			}
			f.pending[x] = len(path) + 1
			defer func() { f.pending[x] = prev }()
			f.follow(x.Fun, append(slices.Clip(path), value.index), yield)
			known := fn != nil && fn.Pkg() != f.pkg && f.knownResult(fn)
			if len(x.Args) > 0 && (known || fn == nil) {
				for _, o := range f.opaqueCalls(x) {
					if o.saved {
						f.opaqueUnlocks(&o, x, yield)
					}
				}
			}
			for i, part := range f.assigned(x.Args) {
				if known && !funcParam(fn, i) {
					continue // such as the parent of context.WithCancel
				}
				f.followValue(part, path, yield)
			}
		}
	case *ast.CompositeLit:
		for _, elt := range x.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				elt = kv.Value
			}
			f.follow(elt, path, yield)
		}
	case *ast.UnaryExpr:
		if x.Op == token.ARROW && holdsFunc(f.bindingType(value)) {
			f.receive(x.X, path, yield)
			return
		}
		f.follow(x.X, path, yield)
	case *ast.IndexExpr:
		f.follow(x.X, path, yield)
	case *ast.IndexListExpr:
		f.follow(x.X, path, yield)
	case *ast.SliceExpr:
		f.follow(x.X, path, yield)
	case *ast.TypeAssertExpr:
		if x.Type == nil || holdsFunc(f.bindingType(value)) { // v.(type) has no type
			f.follow(x.X, path, yield)
		}
	case *ast.StarExpr:
		f.follow(x.X, path, yield)
	case *ast.SelectorExpr, *ast.Ident:
		if sel, ok := x.(*ast.SelectorExpr); ok && f.unlocks(sel) {
			yield(sel)
			return
		}
		v := f.variable(x)
		key := callback{pos: v}
		if s := f.interfaceMethod(x); s != nil {
			key.method = s.Obj().(*types.Func)
		}
		if !seenPath(f.followed, key, path) {
			if key.method != nil {
				f.implementations(key.method, func(fn *ast.FuncDecl, _ *types.Signature) {
					f.follow(fn.Name, path, yield)
				})
			}
			if fn := f.decls[v]; fn != nil && fn.Body != nil {
				if fn.Body != f.body && !f.visited[v] {
					f.visited[v] = true
					f.unlockCalls(fn.Body, yield)
				}
				if len(path) > 0 {
					f.results(fn.Type, fn.Body, path, yield)
				}
			}
			bound := false
			f.eachField(x, func(pos token.Pos) {
				for _, value := range f.values[pos] {
					bound = true
					f.followValue(value, path, yield)
				}
				for _, e := range f.elements[pos] {
					if !e.mapKey {
						bound = true
						f.followValue(e.value, path, yield)
					}
				}
			})
			if f.unknown == nil && (!bound || f.fromOutside(x)) {
				id, _ := x.(*ast.Ident)
				if sel, ok := x.(*ast.SelectorExpr); ok {
					id = sel.Sel
				}
				switch obj := f.info.Uses[id].(type) {
				case *types.Var:
					if holdsFunc(obj.Type()) {
						f.unknown = x
					}
				case *types.Func:
					// A call through a result can invoke a previously
					// stored callback, as with atomic.Value.Load.
					if len(path) > 0 && !f.knownResult(obj) {
						f.unknown = x
					}
				}
			}
		}
	}
}

// receive follows the sends to a local callback channel. An alias or
// an incoming channel can supply a function we cannot see.
func (f *funcs) receive(x ast.Expr, path []int, yield func(*ast.SelectorExpr)) {
	id, _ := ast.Unparen(x).(*ast.Ident)
	v, _ := f.info.Uses[id].(*types.Var)
	if v == nil {
		if f.unknown == nil {
			f.unknown = x
		}
		return
	}
	key := callback{pos: v.Pos()}
	if seenPath(f.followed, key, path) {
		return
	}

	if !f.localSends(v, func(value ast.Expr) { f.follow(value, path, yield) }) && f.unknown == nil {
		f.unknown = x
	}
}

// localSends accepts a channel made here and only used for sends,
// receives, range or close. Other uses may pass the channel on.
func (f *funcs) localSends(v *types.Var, send func(ast.Expr)) bool {
	if v.Pkg() != f.pkg || v.Parent() == f.pkg.Scope() || len(f.values[v.Pos()]) != 1 {
		return false
	}
	call, ok := ast.Unparen(f.values[v.Pos()][0].x).(*ast.CallExpr)
	if !ok || typeutil.Callee(f.info, call) != types.Universe.Lookup("make") {
		return false
	}
	for _, file := range f.files {
		if v.Pos() < file.Pos() || v.Pos() >= file.End() {
			continue
		}
		local := true
		ast.PreorderStack(file, nil, func(n ast.Node, stack []ast.Node) bool {
			name, ok := n.(*ast.Ident)
			if !ok || f.info.Uses[name] != v {
				return local
			}
			switch use := stack[len(stack)-1].(type) {
			case *ast.SendStmt:
				if ast.Unparen(use.Chan) == name {
					send(use.Value)
					return false
				}
			case *ast.RangeStmt:
				if ast.Unparen(use.X) == name {
					return false
				}
			case *ast.UnaryExpr:
				if use.Op == token.ARROW {
					return false
				}
			case *ast.CallExpr:
				if typeutil.Callee(f.info, use) == types.Universe.Lookup("close") {
					return false
				}
			}
			local = false
			return false
		})
		return local
	}
	return false
}

// embeddedReceiver finds the field holding a promoted method's receiver.
func embeddedReceiver(s *types.Selection) *types.Var {
	t := s.Recv()
	var field *types.Var
	for _, i := range s.Index()[:len(s.Index())-1] {
		if ptr, ok := t.Underlying().(*types.Pointer); ok {
			t = ptr.Elem()
		}
		field = t.Underlying().(*types.Struct).Field(i)
		t = field.Type()
	}
	return field
}

func receiverBinding(s *types.Selection, selector ast.Expr, recv binding) binding {
	if len(s.Index()) > 1 {
		// Only the selector retains the embedded receiver path.
		return single(selector)
	}
	return recv
}

func (c *Rewriter) interfaceMethod(x ast.Expr) *types.Selection {
	if sel, ok := ast.Unparen(x).(*ast.SelectorExpr); ok {
		// Promotion through an embedded interface still dispatches dynamically.
		if s := c.info.Selections[sel]; s != nil && s.Kind() != types.FieldVal {
			if types.IsInterface(s.Obj().(*types.Func).Signature().Recv().Type()) {
				return s
			}
		}
	}
	return nil
}

// implementations checks each local method that can supply this interface method.
// Compare signatures rather than the whole interface since a promoted
// method can come from a receiver that lacks the other methods.
func (f *Rewriter) implementations(want *types.Func, visit func(*ast.FuncDecl, *types.Signature)) {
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
			if !gosource.MayMatchMethod(method.Origin().Signature(), want.Signature()) {
				continue
			}
			visit(fn, method.Origin().Signature())
		}
	}
}

func (f *funcs) results(typ *ast.FuncType, body *ast.BlockStmt, path []int, yield func(sel *ast.SelectorExpr)) {
	last := len(path) - 1
	f.resultValues(typ, body, path[last], func(v binding) { f.followValue(v, path[:last], yield) })
}

// A defer can change named results even after an explicit return.
func (c *Rewriter) resultValues(typ *ast.FuncType, body *ast.BlockStmt, index int, visit func(binding)) {
	if typ.Results != nil {
		i := 0
		for _, field := range typ.Results.List {
			for _, id := range field.Names {
				if i == index {
					visit(single(id))
				}
				i++
			}
		}
	}
	returns, ok := c.returns[body]
	if !ok {
		ast.Inspect(body, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				returns = append(returns, c.assigned(n.Results))
			}
			return true
		})
		if c.returns == nil {
			c.returns = map[*ast.BlockStmt][][]binding{}
		}
		c.returns[body] = returns
	}
	for _, values := range returns {
		if index < len(values) && !c.exhausted() {
			visit(values[index])
		}
	}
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
