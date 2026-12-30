package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// The callback's body is known when its constructor always returns
// one literal. Each actor creates at most one environment per call site.
func (c *compiler) closureResult(call *ssa.Call, fn *ssa.Function) bool {
	if _, ok := call.Type().Underlying().(*types.Signature); !ok || !c.actors[call.Parent()] || !singleVisit(call.Block()) || len(fn.Blocks) != 1 {
		return false
	}
	for _, user := range *call.Referrers() {
		switch x := user.(type) {
		case *ssa.DebugRef:
		case *ssa.Phi:
			// environmentJoin checks that every edge uses this factory.
		case *ssa.Call:
			if x.Call.Value != call {
				return false
			}
		default:
			return false
		}
	}
	code := fn.Blocks[0].Instrs
	ret, ok := code[len(code)-1].(*ssa.Return)
	if !ok {
		return false
	}
	lit, ok := ret.Results[0].(*ssa.MakeClosure)
	if !ok || singleUser(lit) != ret {
		return false
	}
	body := lit.Fn.(*ssa.Function)
	for i, b := range lit.Bindings {
		a, ok := b.(*ssa.Alloc)
		if !ok || !a.Heap || slices.Contains(lit.Bindings[:i], b) {
			return false
		}
		t := a.Type().(*types.Pointer).Elem()
		if _, callback := t.Underlying().(*types.Signature); !scalar(t) && !callback {
			return false
		}
		// The slot selector belongs to this constructor or callback.
		// Never let a nested frame refer to it through another address.
		for _, use := range *body.FreeVars[i].Referrers() {
			switch x := use.(type) {
			case *ssa.DebugRef:
			case *ssa.Store:
				if x.Addr != body.FreeVars[i] {
					return false
				}
			case *ssa.UnOp:
				if x.Op != token.MUL {
					return false
				}
			default:
				return false
			}
		}
	}
	for _, ins := range code {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.Alloc:
			if !slices.Contains(lit.Bindings, ssa.Value(x)) {
				return false
			}
		case *ssa.Store:
			if !slices.Contains(lit.Bindings, x.Addr) {
				return false
			}
		case *ssa.MakeClosure:
			if x != lit {
				return false
			}
		default:
			return false
		}
	}
	if c.factories == nil {
		c.factories = map[*ssa.Function]*ssa.MakeClosure{}
	}
	c.factories[fn] = lit
	c.callbacks[call] = body
	return true
}

// A choice between instances of the same closure selects a capture
// slot, not a function body. Only direct actor invocations can use
// the selector, so a suspended callback cannot nest another selection.
func (c *compiler) environmentJoin(x *ssa.Phi) bool {
	if !c.actors[x.Parent()] || len(x.Edges) == 0 {
		return false
	}
	var factory *ssa.Function
	for _, edge := range x.Edges {
		call, ok := edge.(*ssa.Call)
		if !ok || c.callbacks[call] == nil {
			return false
		}
		fn := c.callee(call)
		if c.factories[fn] == nil || factory != nil && factory != fn {
			return false
		}
		factory = fn
	}
	for _, user := range *x.Referrers() {
		switch call := user.(type) {
		case *ssa.DebugRef:
		case *ssa.Call:
			if call.Call.Value != x {
				return false
			}
		default:
			return false
		}
	}
	if c.environments == nil {
		c.environments = map[ssa.Value]*ssa.Function{}
		c.locals = append(c.locals, &cell{field: "environment", local: true, typ: types.Typ[types.Int]})
	}
	c.environments[x] = factory
	c.callbacks[x] = c.factories[factory].Fn.(*ssa.Function)
	c.variable(x)
	return true
}

// The active return PC identifies both the constructor and every
// direct invocation of its result. They must use the same capture
// slots, even if other instances of the function are still live.
func (c *compiler) bindEnvironments() {
	for fn, lit := range c.factories {
		calls := c.calls[fn]
		if len(calls) < 2 {
			continue
		}
		var index strings.Builder
		index.WriteString("[...]int{")
		for i, call := range calls {
			fmt.Fprintf(&index, "%d:%d,", c.pc[call], i)
			for _, user := range *call.Referrers() {
				if invoke, ok := user.(*ssa.Call); ok && c.pc[invoke] != 0 {
					fmt.Fprintf(&index, "%d:%d,", c.pc[invoke], i)
				}
			}
		}
		for _, invoke := range c.calls[lit.Fn.(*ssa.Function)] {
			if c.environments[invoke.Call.Value] == fn {
				fmt.Fprintf(&index, "%d:s.environment,", c.pc[invoke])
			}
		}
		index.WriteString("}[s.callers[depth-1]]")
		for _, b := range lit.Bindings {
			v := c.cells[b]
			if v.target != nil {
				continue
			} // All callers supplied the same function.
			i := slices.Index(c.locals, v)
			c.locals[i] = &cell{field: v.field, typ: types.NewArray(v.typ.Underlying(), int64(len(calls)))}
			v.field += "[" + index.String() + "]"
		}
	}
}

// A function selected by control flow needs only the incoming edge
// number. Each literal still refers to its own fixed capture cells.
func (c *compiler) callbackJoin(x *ssa.Phi) bool {
	sig, ok := x.Type().Underlying().(*types.Signature)
	if !ok || sig.Variadic() || len(x.Edges) == 0 || c.observers[x.Parent()] {
		return false
	}
	var choices []*ssa.Function
	for _, v := range x.Edges {
		var fn *ssa.Function
		switch src := v.(type) {
		case *ssa.Function:
			fn = src
		case *ssa.MakeClosure:
			fn, _ = src.Fn.(*ssa.Function)
		}
		if fn == nil || functionPackage(fn) != c.pkg || !types.Identical(sig, fn.Signature) || c.replacements[fn] != nil || c.intrinsic != nil && c.intrinsic(fn) {
			return false
		}
		choices = append(choices, fn)
	}
	c.bindAlternatives(x, choices)
	return true
}

func (c *compiler) bindAlternatives(x ssa.Value, choices []*ssa.Function) {
	if c.alternatives == nil {
		c.alternatives = map[ssa.Value][]*ssa.Function{}
	}
	c.alternatives[x] = choices
	c.variable(x)
}

func (c *compiler) callSelected(x *ssa.Call, choices []*ssa.Function) error {
	if c.observers[x.Parent()] || c.cleanup(x.Parent()) {
		return at(x.Parent(), x.Pos(), "need an actor call for a selected callback")
	}
	args := c.arguments(x)
	for _, body := range choices {
		for i, p := range body.Params {
			if i == 0 && x.Call.IsInvoke() {
				continue
			}
			if registerType(p.Type()) {
				continue
			}
			if !c.handles[args[i]] || !types.Identical(p.Type(), c.functions[0].Params[0].Type()) {
				return at(x.Parent(), x.Pos(), "need actor or scalar callback arguments")
			}
			c.handles[p] = true
		}
	}
	for r := range choices[0].Signature.Results().Variables() {
		if !registerType(r.Type()) {
			return at(x.Parent(), x.Pos(), "need scalar callback results")
		}
	}
	if c.dispatch == nil {
		c.dispatch = map[*ssa.Call][]*ssa.Function{}
	}
	c.dispatch[x] = choices
	if registerType(x.Type()) {
		c.variable(x)
	}
	return c.linkCall(x)
}
