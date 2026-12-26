package contract

import (
	"go/ast"
	"go/types"
	"slices"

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
}

// opaqueCalls returns the targets of call that have no body here. An
// interface method has one if its receiver may come from elsewhere.
func (c *Rewriter) opaqueCalls(call *ast.CallExpr) []opaqueCall {
	if c.info.Types[call.Fun].IsType() || c.info.Types[call.Fun].IsBuiltin() {
		return nil
	}
	switch typeutil.Callee(c.info, call).(type) {
	case *types.Builtin:
		return nil // unsafe.Slice and similar
	case *types.Func:
		return c.opaqueTarget(call.Fun, call, nil)
	}
	var out []opaqueCall
	known := false
	c.sources(call.Fun, true, func(target ast.Expr, _ int) {
		known = true
		out = c.opaqueTarget(target, call, out)
	})
	if !known {
		out = append(out, opaqueCall{target: call.Fun, args: c.assigned(call.Args)})
	}
	return out
}

func (c *Rewriter) opaqueTarget(target ast.Expr, call *ast.CallExpr, out []opaqueCall) []opaqueCall {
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
	o := opaqueCall{fn: fn, target: target, args: c.assigned(call.Args)}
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
	value func(b binding, keys selections, t types.Type) bool
	// hidden is called for an interface or a function that the package
	// does not supply, so it could be anything.
	hidden func(t types.Type)
}

type reached struct {
	b    binding
	keys selections
	t    types.Type
}

func (r *reach) visit(b binding, keys selections, t types.Type) {
	key := reached{b, keys, t}
	if t == nil || r.seen[key] || r.spent() {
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
	if !r.value(b, keys, t) {
		return
	}
	switch u := t.Underlying().(type) {
	case *types.Signature:
		if b.x == nil {
			r.hidden(t)
		}
	case *types.Pointer:
		r.visit(b, keys.then(dereference), u.Elem())
	case *types.Map:
		r.visit(b, keys.then(selectKey), u.Key())
		r.visit(b, keys.then(selectValue), u.Elem())
	case elementType:
		r.visit(b, keys.then(selectValue), u.Elem())
	case *types.Struct:
		for f := range u.Fields() {
			if f.Pkg() == r.pkg && !f.Exported() {
				continue // only code of this package can name it
			}
			bound := false
			for _, f := range r.views.shared.group(f.Origin()) {
				for _, v := range r.values[f.Pos()] {
					bound = true
					r.visit(v, "", r.bindingType(v))
				}
				for _, e := range r.elements[f.Pos()] {
					bound = true
					r.visit(e.value, "", r.bindingType(e.value))
				}
			}
			// Assume that a library which hides a function in a struct
			// got it from another library.
			if !bound && (f.Pkg() == r.pkg || libraryOf(f.Pkg()) == nil) {
				r.visit(binding{}, "", f.Type())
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
			if path == "sync/atomic" && o.fn.Signature().Recv() == nil && len(operands) > 0 {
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

func (c *Rewriter) operandWrites(o *opaqueCall, operands []binding, store func(binding, selections), whole func(types.Type)) {
	fills := o.lib == nil || o.lib.fills
	r := reach{Rewriter: c, hidden: func(types.Type) {}}
	r.value = func(b binding, keys selections, t types.Type) bool {
		if b.x == nil {
			return false
		}
		switch u := t.Underlying().(type) {
		case *types.Pointer:
			if syncType(u.Elem()) != "" || atomicField(u.Elem()) {
				return false // synchronizes its own accesses
			}
			if n, ok := types.Unalias(u.Elem()).(*types.Named); ok && n.Obj().Pkg() == c.pkg && !fills {
				if _, ok := n.Underlying().(*types.Struct); ok {
					return false // at most its methods change it
				}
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
			// A callback hands over what it returns.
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
			return false
		}
		return true
	}
	for _, b := range operands {
		r.visit(b, "", c.bindingType(b))
	}
}
