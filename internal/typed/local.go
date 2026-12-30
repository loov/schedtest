package typed

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// go/ssa leaves some result cells in memory when a function has
// defers. A cell used only by direct loads and stores is a mutable
// local. Its address can never cross an invocation boundary.
func privateScalar(a *ssa.Alloc) bool {
	if a.Heap || !scalar(a.Type().(*types.Pointer).Elem()) {
		return false
	}
	for _, ins := range *a.Referrers() {
		switch x := ins.(type) {
		case *ssa.DebugRef:
		case *ssa.UnOp:
			if x.Op != token.MUL || x.X != a {
				return false
			}
		case *ssa.Store:
			if x.Addr != a {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Only allocations lowered to Go locals kill a variable on store.
// A write to a captured cell may suspend with its input still live.
func (c *compiler) localVariable(addr ssa.Value) bool {
	_, ok := addr.(*ssa.Alloc)
	return ok && c.vars[addr] != ""
}

func localType(v ssa.Value) types.Type {
	if _, ok := v.Type().Underlying().(*types.Slice); ok {
		return types.Typ[types.Int]
	}
	if _, ok := v.(*ssa.IndexAddr); ok {
		return types.Typ[types.Int]
	}
	if a, ok := v.(*ssa.Alloc); ok {
		return a.Type().(*types.Pointer).Elem().Underlying()
	}
	return v.Type().Underlying()
}

func zeroValue(t types.Type) string {
	if rowValue(t) {
		return t.Underlying().String() + "{}"
	}
	if textType(t) {
		return `""`
	}
	if types.Identical(t.Underlying(), types.Typ[types.Bool]) {
		return "false"
	}
	return "0"
}

// An allocation in the actor entry body belongs to a single actor.
// Give escaping scalars a stable address in that actor's snapshot so
// synchronous callbacks and helpers can share updates across pauses.
func (c *compiler) actorLocal(a *ssa.Alloc) bool {
	if !c.actors[a.Parent()] || !singleVisit(a.Block()) {
		return false
	}
	t := a.Type().(*types.Pointer).Elem()
	v := &cell{typ: t, local: true}
	switch {
	case scalar(t):
		v.field = fmt.Sprintf("local%d", len(c.locals))
		c.locals = append(c.locals, v)
	case types.Identical(t, a.Parent().Params[0].Type()):
		// The address of the current handle can be captured, but its
		// initializer must dominate every read and closure creation.
		var store *ssa.Store
		for _, user := range *a.Referrers() {
			if x, ok := user.(*ssa.Store); ok {
				if store != nil || x.Addr != a || x.Val != a.Parent().Params[0] {
					return false
				}
				store = x
			}
		}
		if store == nil {
			return false
		}
		for _, user := range *a.Referrers() {
			switch user.(type) {
			case *ssa.DebugRef, *ssa.Store:
				continue
			case *ssa.UnOp, *ssa.MakeClosure:
			default:
				return false
			}
			if !store.Block().Dominates(user.Block()) {
				return false
			}
			if store.Block() == user.Block() {
				code := c.code(store.Block())
				if slices.Index(code, ssa.Instruction(store)) >= slices.Index(code, user) {
					return false
				}
			}
		}
		v.handle = true
		c.omit[store] = true
		c.access(store, "write")
	default:
		return false
	}
	c.cells[a] = v
	c.omit[a] = true
	return true
}

func (v *cell) reference() string {
	if v.local {
		return "s." + v.field
	}
	return "w.Shared." + v.field
}
