package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// One constructor call can return several callbacks sharing the same
// captures. The constructor site identifies the instance even when a
// helper forwards one callback and returns a pointer from another.
type closureFactory struct {
	borrowed bool
	literals []*ssa.MakeClosure
	bindings []ssa.Value
	exposed  map[*ssa.Function]ssa.Value
}

func singleReturn(fn *ssa.Function) *ssa.Return {
	if fn == nil || len(fn.Blocks) != 1 {
		return nil
	}
	code := fn.Blocks[0].Instrs
	ret, _ := code[len(code)-1].(*ssa.Return)
	return ret
}

func (c *compiler) closureResult(call *ssa.Call, fn *ssa.Function, index int) bool {
	if _, ok := fn.Signature.Results().At(index).Type().Underlying().(*types.Signature); !ok || !singleVisit(call.Block()) {
		return false
	}
	ret := singleReturn(fn)
	if ret == nil {
		return false
	}
	origin := call
	slot := index
	if ext, ok := ret.Results[index].(*ssa.Extract); ok {
		inner, ok := ext.Tuple.(*ssa.Call)
		if !ok || !c.actors[call.Parent()] || inner.Call.StaticCallee() == nil {
			return false
		}
		origin, slot = inner, ext.Index
		fn = c.callee(inner)
		ret = singleReturn(fn)
		if ret == nil {
			return false
		}
	}
	f := c.factories[fn]
	if f == nil {
		f = inspectFactory(ret)
		if f == nil {
			return false
		}
		if c.factories == nil {
			c.factories = map[*ssa.Function]*closureFactory{}
			c.origins = map[ssa.Value]*ssa.Call{}
		}
		c.factories[fn] = f
	}
	for _, result := range results(call) {
		if resultIndex(result) != index {
			continue
		}
		for _, user := range *result.Referrers() {
			switch x := user.(type) {
			case *ssa.DebugRef:
			case *ssa.Phi:
				if result != call || origin != call {
					return false
				}
			case *ssa.Return:
				if c.actors[call.Parent()] || x != singleReturn(call.Parent()) {
					return false
				}
			case *ssa.Call:
				if x.Call.Value != result {
					return false
				}
			default:
				return false
			}
		}
		c.callbacks[result] = f.literals[slot].Fn.(*ssa.Function)
		c.origins[result] = origin
	}
	return true
}

func inspectFactory(ret *ssa.Return) *closureFactory {
	f := &closureFactory{exposed: map[*ssa.Function]ssa.Value{}}
	for _, result := range ret.Results {
		lit, ok := result.(*ssa.MakeClosure)
		if !ok || singleUser(lit) != ret {
			return nil
		}
		f.literals = append(f.literals, lit)
		body := lit.Fn.(*ssa.Function)
		for i, b := range lit.Bindings {
			a, ok := b.(*ssa.Alloc)
			if !ok || !a.Heap || slices.Contains(lit.Bindings[:i], b) {
				return nil
			}
			if !slices.Contains(f.bindings, b) {
				f.bindings = append(f.bindings, b)
			}
			t := a.Type().(*types.Pointer).Elem()
			free := body.FreeVars[i]
			if _, callback := t.Underlying().(*types.Signature); !scalar(t) && !callback {
				switch u := t.Underlying().(type) {
				case *types.Pointer:
					if !scalar(u.Elem()) {
						return nil
					}
				case *types.Slice:
					if !scalar(u.Elem()) {
						return nil
					}
				default:
					return nil
				}
				if !readOnlyCapture(free) {
					return nil
				}
				f.borrowed = true
				continue
			}
			for _, use := range *free.Referrers() {
				switch x := use.(type) {
				case *ssa.DebugRef:
				case *ssa.Store:
					if x.Addr != free {
						return nil
					}
				case *ssa.UnOp:
					if x.Op != token.MUL {
						return nil
					}
				case *ssa.Return:
					if !scalar(t) || len(x.Results) != 1 || x != singleReturn(body) {
						return nil
					}
					f.exposed[body] = a
				default:
					return nil
				}
			}
		}
	}
	for _, ins := range ret.Block().Instrs {
		switch x := ins.(type) {
		case *ssa.DebugRef, *ssa.Return:
		case *ssa.Alloc:
			if !slices.Contains(f.bindings, ssa.Value(x)) {
				return nil
			}
		case *ssa.Store:
			if !slices.Contains(f.bindings, x.Addr) {
				return nil
			}
		case *ssa.MakeClosure:
			if !slices.Contains(f.literals, x) {
				return nil
			}
		default:
			return nil
		}
	}
	return f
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
	c.callbacks[x] = c.factories[factory].literals[0].Fn.(*ssa.Function)
	c.variable(x)
	return true
}

// The active return PC selects a capture slot inside constructors and
// callbacks. A pointer returned by a callback must name a concrete
// slot even after the caller has popped that PC.
func (c *compiler) bindEnvironments() error {
	for _, fn := range c.functions {
		factory := c.factories[fn]
		if factory == nil {
			continue
		}
		calls := c.calls[fn]
		for _, call := range calls {
			if !c.actors[call.Parent()] {
				outer := c.calls[call.Parent()]
				if len(outer) != 1 || !c.actors[outer[0].Parent()] || !singleVisit(outer[0].Block()) {
					return at(fn, fn.Pos(), "need one invocation of a closure constructor wrapper")
				}
			}
		}
		if len(calls) < 2 {
			continue
		}
		if factory.borrowed {
			return at(fn, fn.Pos(), "need one constructor for a borrowed capture")
		}
		var index strings.Builder
		index.WriteString("[...]int{")
		for i, call := range calls {
			fmt.Fprintf(&index, "%d:%d,", c.pc[call], i)
		}
		addresses := map[ssa.Value][]int{}
		for _, lit := range factory.literals {
			body := lit.Fn.(*ssa.Function)
			for _, invoke := range c.calls[body] {
				if c.environments[invoke.Call.Value] == fn {
					if factory.exposed[body] != nil {
						return at(body, body.Pos(), "need a fixed instance for a returned pointer")
					}
					fmt.Fprintf(&index, "%d:s.environment,", c.pc[invoke])
					continue
				}
				site := slices.Index(calls, c.origins[invoke.Call.Value])
				if site < 0 {
					return at(body, body.Pos(), "need the constructor site for this callback")
				}
				fmt.Fprintf(&index, "%d:%d,", c.pc[invoke], site)
				if b := factory.exposed[body]; b != nil {
					if c.refs.captured == nil {
						c.refs.captured = map[*ssa.Call]int{}
					}
					if addresses[b] == nil {
						src := c.cells[b]
						for i := range calls {
							slot := &cell{typ: src.typ, local: true, field: fmt.Sprintf("%s[%d]", src.field, i)}
							addresses[b] = append(addresses[b], c.refs.number(slot))
						}
					}
					c.refs.captured[invoke] = addresses[b][site]
				}
			}
		}
		index.WriteString("}[s.callers[depth-1]]")
		for _, b := range factory.bindings {
			v := c.cells[b]
			if v.target != nil {
				continue
			}
			i := slices.Index(c.locals, v)
			if i < 0 {
				return at(fn, b.Pos(), "need an actor capture slot")
			}
			c.locals[i] = &cell{field: v.field, typ: types.NewArray(v.typ.Underlying(), int64(len(calls)))}
			v.field += "[" + index.String() + "]"
		}
	}
	return nil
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

// A callback can read through a captured slice or pointer and pass
// that binding to a nested literal. Rebinding it would invalidate the
// original array or element selected by the constructor.
func readOnlyCapture(v *ssa.FreeVar) bool {
	for _, use := range *v.Referrers() {
		switch x := use.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp:
			if x.Op != token.MUL {
				return false
			}
		case *ssa.MakeClosure:
			for i, b := range x.Bindings {
				if b == v && !readOnlyCapture(x.Fn.(*ssa.Function).FreeVars[i]) {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

// A checked offset returned by a helper has to survive the factory
// frame. Save the reference in the actor like any other pointer slot.
func (c *compiler) captureReference(p *ssa.Parameter) {
	store, ok := singleUser(p).(*ssa.Store)
	if !ok || store.Val != p || c.refs.slots[store.Addr] {
		return
	}
	a, ok := store.Addr.(*ssa.Alloc)
	if !ok || !a.Heap {
		return
	}
	ret := singleReturn(p.Parent())
	if ret == nil {
		return
	}
	f := inspectFactory(ret)
	if f == nil || !f.borrowed || !slices.Contains(f.bindings, ssa.Value(a)) {
		return
	}
	c.cells[a] = c.referenceSlot()
	c.refs.slots[a] = true
	c.omit[a] = true
}
