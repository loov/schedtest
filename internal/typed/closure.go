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
		if !ok || !a.Heap || !scalar(a.Type().(*types.Pointer).Elem()) || slices.Contains(lit.Bindings[:i], b) {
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
		index.WriteString("}[s.callers[depth-1]]")
		for _, b := range lit.Bindings {
			v := c.cells[b]
			i := slices.Index(c.locals, v)
			c.locals[i] = &cell{field: v.field, typ: types.NewArray(v.typ.Underlying(), int64(len(calls)))}
			v.field += "[" + index.String() + "]"
		}
	}
}
