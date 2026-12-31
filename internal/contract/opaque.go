package contract

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

// opaqueCall is one possible target of a call whose body lies outside the
// package, so its effects follow from what the call hands over.
type opaqueCall struct {
	fn       *types.Func // nil if the call goes through an unknown value
	lib      *library    // nil if fn could do anything
	recv     ast.Expr    // nil for a function or if a promoted field holds it
	promoted *types.Selection
	target   ast.Expr
	args     []binding
	saved    bool // only a call of the result can run this callback
}

// opaqueCalls returns the targets of call that have no body here. An
// interface method has one if its receiver may come from elsewhere.
func (c *Rewriter) opaqueCalls(call *ast.CallExpr) []opaqueCall {
	if c.info.Types[call.Fun].IsType() || c.info.Types[call.Fun].IsBuiltin() {
		return nil
	}
	args := c.assigned(call.Args)
	switch fn := typeutil.Callee(c.info, call).(type) {
	case *types.Builtin:
		return nil // unsafe.Slice and similar
	case *types.Func:
		out := c.opaqueCallbacks(collection(fn), args, c.opaqueTarget(call.Fun, args, nil))
		return c.passedCalls(fn, args, out)
	}
	var out []opaqueCall
	known := false
	c.sources(call.Fun, true, func(target ast.Expr, _ int) {
		known = true
		out = c.opaqueTarget(target, args, out)
		out = c.opaqueCallbacks(c.collectionTarget(target), args, out)
		out = c.passedCalls(typeutil.StaticCallee(c.info, &ast.CallExpr{Fun: target}), args, out)
	})
	if !known {
		out = append(out, opaqueCall{target: call.Fun, args: args})
	}
	return out
}

// opaqueCallbacks adds the calls of a function without a body here that a
// collection operation makes. The function gets the elements.
func (c *Rewriter) opaqueCallbacks(op collectionOp, args []binding, out []opaqueCall) []opaqueCall {
	if !op.callback() && (op != collectOp || len(args) < 2) {
		return out
	}
	fn := args[len(args)-1]
	sig, ok := c.bindingType(fn).Underlying().(*types.Signature)
	if !ok {
		return out // untyped nil
	}
	var values []binding
	for i := range sig.Params().Len() {
		if op == collectOp {
			// Any value of the iterator can be either operand.
			c.yielded(args[0], func(v binding) { values = append(values, v) })
		} else if v := c.callbackArg(op, sig, args, i); v.x != nil {
			values = append(values, v)
		}
	}
	known := false
	c.sourceValues(fn, true, func(target ast.Expr, _ int) {
		known = true
		out = c.opaqueTarget(target, values, out)
	})
	if !known {
		out = append(out, opaqueCall{target: fn.x, args: values})
	}
	return out
}

// passedCalls adds the calls of a function without a body here that another
// known library makes, as in once.Do(r.Close). The function gets nothing
// that the program passes along.
func (c *Rewriter) passedCalls(fn *types.Func, args []binding, out []opaqueCall) []opaqueCall {
	if fn == nil || fn.Pkg() == c.pkg || libraryOf(fn.Pkg()) == nil || spawns(fn) {
		return out
	}
	if op := collection(fn); op != otherOp && op != partsOp {
		return out
	}
	start := len(out)
	for i, arg := range args {
		if funcParam(fn, i) {
			c.sourceValues(arg, true, func(target ast.Expr, _ int) { out = c.opaqueTarget(target, nil, out) })
		}
	}
	if len(out) > start && resultCalls(fn) {
		for i := start; i < len(out); i++ {
			out[i].saved = true
		}
	}
	return out
}

func (c *Rewriter) opaqueTarget(target ast.Expr, args []binding, out []opaqueCall) []opaqueCall {
	target = ast.Unparen(target)
	if x, ok := target.(*ast.IndexExpr); ok {
		target = ast.Unparen(x.X)
	} else if x, ok := target.(*ast.IndexListExpr); ok {
		target = ast.Unparen(x.X)
	}
	fn := typeutil.StaticCallee(c.info, &ast.CallExpr{Fun: target})
	iface := c.interfaceMethod(target)
	if iface != nil {
		fn = iface.Obj().(*types.Func)
	}
	if fn == nil || iface == nil && c.hasBody(fn) {
		return out // a function literal or a declaration
	}
	o := opaqueCall{fn: fn, target: target, args: args}
	if fn.Pkg() != c.pkg {
		o.lib = libraryOf(fn.Pkg())
	}
	if sel, ok := target.(*ast.SelectorExpr); ok {
		if s := c.info.Selections[sel]; s != nil {
			o.recv = sel.X
			if s.Kind() == types.MethodExpr {
				if len(o.args) == 0 || o.args[0].index != 0 || len(o.args) > 1 && o.args[1].x == o.args[0].x {
					// One call supplies the receiver and the arguments.
					o.recv = nil
				} else {
					o.recv, o.args = o.args[0].x, o.args[1:]
				}
			}
			if len(s.Index()) > 1 {
				o.recv, o.promoted = nil, s
			}
		}
	}
	if iface != nil && !c.leavesPackage(&o) {
		return out
	}
	return append(out, o)
}

// receivers returns the values that the call may use as its receiver.
func (c *Rewriter) receivers(o *opaqueCall) []binding {
	if o.promoted != nil {
		return c.values[embeddedReceiver(o.promoted).Pos()]
	}
	if o.recv != nil {
		return []binding{single(o.recv)}
	}
	return nil
}

// leavesPackage reports whether an interface method can run code from
// elsewhere. The analysis follows the methods declared here by itself.
func (c *Rewriter) leavesPackage(o *opaqueCall) bool {
	recvs := c.receivers(o)
	leaves := len(recvs) == 0
	for _, recv := range recvs {
		c.traceValues(search{
			unbound: func() { leaves = true },
			concrete: func(b binding) {
				t := c.bindingType(b)
				m, _, _ := types.LookupFieldOrMethod(t, true, c.pkg, o.fn.Name())
				if m, ok := m.(*types.Func); ok && !c.hasBody(m) {
					leaves = true
				}
			},
		}, recv)
	}
	return leaves
}

func (c *Rewriter) hasBody(fn *types.Func) bool {
	decl := c.decls[fn.Origin().Pos()]
	return fn.Pkg() == c.pkg && decl != nil && decl.Body != nil
}

// reach visits the values that code outside the package can get at from
// an operand of a call.
type reach struct {
	*Rewriter
	seen map[reached]bool
	// value reports whether the code can go on to the parts of a value.
	// The binding has no expression if only the type is known.
	value func(b binding, keys selections, t types.Type, addressable bool) bool
	// A decoder can take the address of a temporary map entry.
	mapTemps bool
	// hidden is called for an interface or a function that the package
	// does not supply, so it could be anything.
	hidden func(t types.Type)
}

type reached struct {
	b           binding
	keys        selections
	t           types.Type
	addressable bool
}

func (r *reach) visit(b binding, keys selections, t types.Type) {
	r.part(b, keys, t, false)
}

// A call receives a copy of its arguments. It may still take the address
// of their pointees and slice elements, or of fields and array elements
// of an addressable value. An interface always supplies a copy again.
func (r *reach) part(b binding, keys selections, t types.Type, addressable bool) {
	key := reached{b, keys, t, addressable}
	if t == nil || r.seen[key] || r.spent(keys) {
		return
	}
	if r.seen == nil {
		r.seen = map[reached]bool{}
	}
	r.seen[key] = true
	if types.IsInterface(t) {
		if b.x == nil {
			r.hidden(t)
			return
		}
		open := false
		r.traceValues(search{
			keys:     keys,
			unbound:  func() { open = true },
			concrete: func(v binding) { r.visit(v, "", r.bindingType(v)) },
		}, b)
		if open {
			r.hidden(t)
		}
		return
	}
	if !r.value(b, keys, t, addressable) {
		return
	}
	switch u := t.Underlying().(type) {
	case *types.Signature:
		if b.x == nil {
			r.hidden(t)
		}
	case *types.Pointer:
		r.part(b, keys+dereference, u.Elem(), true)
	case *types.Map:
		r.part(b, keys+selectKey, u.Key(), r.mapTemps)
		r.part(b, keys+selectValue, u.Elem(), r.mapTemps)
	case *types.Array:
		r.part(b, keys+selectValue, u.Elem(), addressable)
	case *types.Slice:
		r.part(b, keys+selectValue, u.Elem(), true)
	case elementType:
		r.visit(b, keys+selectValue, u.Elem())
	case *types.Struct:
		for f := range u.Fields() {
			if f.Pkg() == r.pkg && !f.Exported() {
				continue // only code of this package can name it
			}
			fieldAddr := addressable && !types.IsInterface(f.Type())
			bound := false
			for _, f := range r.views.shared.group(f.Origin()) {
				for _, v := range r.values[f.Pos()] {
					bound = true
					r.part(v, "", r.bindingType(v), fieldAddr)
				}
				for _, e := range r.elements[f.Pos()] {
					bound = true
					r.part(e.value, "", r.bindingType(e.value), fieldAddr)
				}
			}
			// Assume that a library which hides a function in a struct
			// got it from another library.
			if !bound && (f.Pkg() == r.pkg || libraryOf(f.Pkg()) == nil) {
				r.part(binding{}, "", f.Type(), fieldAddr)
			}
		}
	}
}

// opaqueWrites marks the memory that a call may change outside the
// package. store records the memory that b leads to after the selections,
// and whole every field of a type.
func (c *Rewriter) opaqueWrites(o *opaqueCall, store func(binding, selections), whole func(types.Type)) {
	operands := slices.Clone(o.args)
	if o.fn != nil && o.lib != nil && o.fn.Pkg() != nil {
		if path := o.fn.Pkg().Path(); path == "sync" || path == "sync/atomic" {
			// These synchronize the memory of the receiver or behind the
			// first argument, but can return the other arguments later.
			if atomicFunction(o.fn) && len(operands) > 0 {
				operands = operands[1:]
			}
			c.operandWrites(o, operands, store, whole)
			return
		}
		switch {
		case listed(o.fn, o.lib.reads), listed(o.fn, o.lib.views):
			return
		case listed(o.fn, o.lib.writes):
			if o.fn.Signature().Recv() != nil {
				operands = nil
			} else if len(operands) > 0 {
				operands = operands[:1]
			}
		}
	} else if o.fn != nil && o.fn.Pkg() == nil {
		return // the Error method
	}
	if o.promoted != nil && o.promoted.Kind() == types.MethodVal {
		store(single(o.target), "")
	}
	c.operandWrites(o, append(c.receivers(o), operands...), store, whole)
}

// ownMethods reports whether each method that the package can call on a
// value of type t has a body here, which shows what it changes.
func (c *Rewriter) ownMethods(lib *library, t types.Type) bool {
	if n := namedType(t); n == nil || n.Obj().Pkg() != c.pkg {
		return false
	}
	for name := range strings.FieldsSeq(lib.calls) {
		obj, _, _ := types.LookupFieldOrMethod(t, true, c.pkg, name)
		if m, ok := obj.(*types.Func); ok && !c.hasBody(m) {
			return false
		}
	}
	return true
}

func (c *Rewriter) operandWrites(o *opaqueCall, operands []binding, store func(binding, selections), whole func(types.Type)) {
	fills := o.lib == nil || o.lib.fills
	r := reach{Rewriter: c, hidden: func(types.Type) {}}
	r.value = func(b binding, keys selections, t types.Type, _ bool) bool {
		if b.x == nil {
			return false
		}
		if sorts(o.fn) && c.ownMethods(o.lib, t) {
			return false // it keeps no part of its operand
		}
		switch u := t.Underlying().(type) {
		case *types.Pointer:
			if syncType(u.Elem()) != "" || atomicField(u.Elem()) {
				return false // synchronizes its own accesses
			}
			if _, ok := u.Elem().Underlying().(*types.Struct); ok && !fills && c.ownMethods(o.lib, t) {
				return false // at most its methods change it
			}
			store(b, keys)
			if fills {
				whole(u.Elem())
			}
		case *types.Slice, *types.Map:
			store(b, keys)
			if fills {
				whole(u.(elementType).Elem())
			}
		case *types.Signature:
			// A callback hands over what it returns and what it passes to
			// a function that it gets, such as the yield of an iterator.
			c.traceValues(search{calls: true, keys: keys, found: func(fun ast.Expr, _ int) {
				c.yields(fun, func(v binding) { r.visit(v, "", c.bindingType(v)) })
			}}, b)
			for i := range u.Results().Len() {
				if !storedReference(u.Results().At(i).Type()) {
					continue
				}
				c.traceValues(search{calls: true, keys: keys, found: func(fun ast.Expr, _ int) {
					result := func(v binding) { r.visit(v, "", c.bindingType(v)) }
					if lit, ok := fun.(*ast.FuncLit); ok && lit.Type != nil {
						c.resultValues(lit.Type, lit.Body, i, result)
					} else if fn := c.decls[c.variable(fun)]; fn != nil && fn.Body != nil {
						c.resultValues(fn.Type, fn.Body, i, result)
					}
				}}, b)
			}
			return false
		case *types.Basic:
			if u.Kind() == types.UnsafePointer {
				store(b, keys)
			}
			return false
		}
		return true
	}
	for _, b := range operands {
		r.visit(b, "", c.bindingType(b))
	}
}

// yielded visits the values that a function value passes to the functions
// among its arguments.
func (c *Rewriter) yielded(fun binding, visit func(binding)) {
	c.traceValues(search{calls: true, found: func(fun ast.Expr, _ int) { c.yields(fun, visit) }}, fun)
}

// yields is yielded for one function. If fun passes such a function on, it counts as a callback of
// the function that gets it.
func (c *Rewriter) yields(fun ast.Expr, visit func(binding)) {
	var typ *ast.FuncType
	var body *ast.BlockStmt
	switch e := fun.(type) {
	case *ast.CallExpr:
		if c.collectionTarget(e.Fun).iterator() {
			c.bindIterator(e, func(_ int, v binding) bool { visit(v); return false })
		}
		return
	case *ast.FuncLit:
		typ, body = e.Type, e.Body
	default:
		if fn := c.decls[c.variable(fun)]; fn != nil {
			typ, body = fn.Type, fn.Body
		}
	}
	if typ == nil || body == nil {
		return
	}
	callbacks := map[token.Pos]bool{}
	for _, field := range typ.Params.List {
		if _, ok := c.info.TypeOf(field.Type).Underlying().(*types.Signature); ok {
			for _, name := range field.Names {
				callbacks[name.Pos()] = true
			}
		}
	}
	if len(callbacks) == 0 {
		return
	}
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		args := c.assigned(call.Args)
		if callbacks[c.variable(ast.Unparen(call.Fun))] {
			for _, arg := range args {
				visit(arg)
			}
			return true
		}
		for _, arg := range args {
			if callbacks[c.variable(ast.Unparen(arg.x))] {
				visit(single(call.Fun))
			}
		}
		return true
	})
}

// opaqueUnlocks passes to yield the unlock calls that a call may make
// outside the package, by calling back methods and functions that an
// operand holds. It sets f.unknown if the call could release a lock that
// it gets.
func (f *funcs) opaqueUnlocks(o *opaqueCall, call *ast.CallExpr, yield func(*ast.SelectorExpr)) {
	unknown := func() {
		if f.unknown == nil {
			f.unknown = call.Fun
		}
	}
	recvs := f.receivers(o)
	if o.fn == nil || o.lib == nil {
		if o.fn != nil && o.fn.Signature().Recv() != nil && len(recvs) == 0 {
			unknown()
		}
		f.handsLock(append(recvs, o.args...), unknown, yield)
		return
	}
	if closes(o.fn) && f.unknownReceiver(recvs) {
		unknown()
	}
	calls := strings.Fields(o.lib.calls)
	r := reach{Rewriter: f.Rewriter, mapTemps: o.lib.fills && !listed(o.fn, o.lib.reads) && !listed(o.fn, o.lib.writes)}
	// follow checks the method m that a value of type t supplies.
	follow := func(b binding, t types.Type, m *types.Func) {
		if types.IsInterface(m.Signature().Recv().Type()) {
			f.implementations(m, func(decl *ast.FuncDecl, _ *types.Signature) { f.follow(decl.Name, nil, yield) })
		} else if m.Pkg() == f.pkg {
			if decl := f.decls[m.Origin().Pos()]; decl != nil {
				f.follow(decl.Name, nil, yield)
			}
		} else if libraryOf(m.Pkg()) == nil {
			f.handsLock([]binding{b}, unknown, yield)
		}
	}
	r.hidden = func(t types.Type) {
		// Any type of the package that fits can be behind it.
		iface := t.Underlying().(*types.Interface)
		for _, file := range f.files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv == nil || !slices.Contains(calls, fn.Name.Name) {
					continue
				}
				recv := f.info.TypeOf(fn.Recv.List[0].Type)
				if _, generic := types.Unalias(t).(*types.TypeParam); generic || types.Implements(recv, iface) || types.Implements(types.NewPointer(recv), iface) {
					f.follow(fn.Name, nil, yield)
				}
			}
		}
	}
	r.value = func(b binding, keys selections, t types.Type, addressable bool) bool {
		for _, name := range calls {
			obj, _, _ := types.LookupFieldOrMethod(t, addressable, f.pkg, name)
			if m, ok := obj.(*types.Func); ok && (b.x != nil || m.Pkg() == f.pkg) {
				follow(b, t, m)
			}
		}
		if b.x == nil {
			// A zero-valued field can still have local methods, as can
			// its own fields or array elements. There is no expression
			// to trace back to a constructor.
			switch t.Underlying().(type) {
			case *types.Struct, *types.Array:
				return len(calls) > 0
			}
			return false
		}
		if n := namedType(t); n != nil && n.Obj().Pkg() != f.pkg && libraryOf(n.Obj().Pkg()) != nil {
			// A value of a library can hold what its constructor got, and
			// its exported fields can hold functions for it to call.
			f.traceValues(search{keys: keys, made: func(made *ast.CallExpr) {
				for _, p := range f.opaqueCalls(made) {
					for _, b := range append(f.receivers(&p), p.args...) {
						r.visit(b, "", f.bindingType(b))
					}
				}
			}}, b)
			if st, ok := n.Underlying().(*types.Struct); ok {
				for field := range st.Fields() {
					for _, v := range f.values[field.Origin().Pos()] {
						if _, ok := field.Type().Underlying().(*types.Signature); ok {
							f.followValue(v, nil, yield)
						}
					}
				}
			}
		}
		return len(calls) > 0
	}
	for _, b := range append(recvs, o.args...) {
		if t := f.bindingType(b); t != nil {
			r.visit(b, "", t)
		}
	}
	if o.fn.Pkg() != nil {
		for _, b := range f.installed(o.fn.Pkg()) {
			if _, ok := f.bindingType(b).Underlying().(*types.Signature); ok {
				f.followValue(b, nil, yield)
			} else {
				r.visit(b, "", f.bindingType(b))
			}
		}
	}
}

// closes reports whether fn is the method of io.Closer. A library calls
// the methods of its other interfaces for one purpose, such as reading
// or formatting. A Close from elsewhere can well release what it guards.
func closes(fn *types.Func) bool {
	if fn.Pkg() == nil || fn.Pkg().Path() != "io" {
		return false
	}
	closer := fn.Pkg().Scope().Lookup("Closer")
	obj, _, _ := types.LookupFieldOrMethod(closer.Type(), false, fn.Pkg(), "Close")
	return obj == fn
}

// unknownReceiver reports whether the receivers may include a value that
// neither this package nor a function of a known library made.
func (c *Rewriter) unknownReceiver(recvs []binding) bool {
	if len(recvs) == 0 {
		return true
	}
	unknown := 0
	for _, recv := range recvs {
		c.traceValues(search{
			concrete: func(binding) {},
			unbound:  func() { unknown++ },
			made: func(call *ast.CallExpr) { // follows unbound
				calls := c.opaqueCalls(call)
				if len(calls) > 0 && !slices.ContainsFunc(calls, func(o opaqueCall) bool {
					// A method such as sync.Map.Load can return any value.
					return o.lib == nil || o.fn.Signature().Recv() != nil
				}) {
					unknown--
				}
			},
		}, recv)
	}
	return unknown > 0
}

// installed returns what the package installs with calls such as
// log.SetOutput. It does not tell apart the values that they install it in.
func (c *Rewriter) installed(pkg *types.Package) []binding {
	path := pkg.Path()
	if path == "log/slog" {
		path = "log"
	}
	if lib := libraryOf(pkg); lib == nil || lib.installs == "" {
		return nil
	}
	if c.installs == nil {
		c.installs = map[string][]binding{}
		for _, file := range c.files {
			for n := range ast.Preorder(file) {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					continue
				}
				for _, o := range c.opaqueCalls(call) {
					if o.fn == nil || o.lib == nil || o.fn.Pkg() == nil || !listed(o.fn, o.lib.installs) {
						continue
					}
					to := o.fn.Pkg().Path()
					if to == "log/slog" {
						to = "log"
					}
					c.installs[to] = append(c.installs[to], o.args...)
				}
			}
		}
	}
	return c.installs[path]
}

func namedType(t types.Type) *types.Named {
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}
	n, _ := types.Unalias(t).(*types.Named)
	return n
}

// handsLock follows every method and function that unknown code can call
// on the operands. It calls unknown if the code can get at a lock.
func (f *funcs) handsLock(operands []binding, unknown func(), yield func(*ast.SelectorExpr)) {
	r := reach{Rewriter: f.Rewriter, hidden: func(types.Type) { unknown() }}
	r.value = func(b binding, keys selections, t types.Type, _ bool) bool {
		if n := namedType(t); n != nil && n.Obj().Pkg() != nil && n.Obj().Pkg() != f.pkg {
			if lib := libraryOf(n.Obj().Pkg()); lib != nil && syncType(n) == "" {
				return true // its own locks guard nothing here
			}
		}
		if _, ok := t.Underlying().(*types.Signature); ok && b.x != nil {
			if keys == "" {
				f.followValue(b, nil, yield)
				return false
			}
			f.sourceValues(b, true, func(target ast.Expr, _ int) { f.follow(target, nil, yield) })
			return false
		}
		switch syncType(t) {
		case "sync.Mutex", "sync.RWMutex", "sync.Cond":
			unknown()
			return false
		case "":
		default:
			return true // a sync.Pool can hold a function
		}
		if _, ok := t.Underlying().(*types.Pointer); !ok {
			t = types.NewPointer(t) // a variable has the methods of both
		}
		for m := range types.NewMethodSet(t).Methods() {
			fn := m.Obj().(*types.Func)
			if !fn.Exported() {
				continue // only code of this package can name it
			}
			if lockSignature(fn) && strings.HasSuffix(fn.Name(), "Unlock") {
				unknown()
				return false
			}
			if types.IsInterface(fn.Signature().Recv().Type()) {
				f.implementations(fn, func(decl *ast.FuncDecl, _ *types.Signature) { f.follow(decl.Name, nil, yield) })
			} else if decl := f.decls[fn.Origin().Pos()]; decl != nil && fn.Pkg() == f.pkg {
				f.follow(decl.Name, nil, yield)
			}
		}
		return true
	}
	for _, b := range operands {
		if t := f.bindingType(b); t != nil {
			r.visit(b, "", t)
		}
	}
}
